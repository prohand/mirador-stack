// SPDX-License-Identifier: GPL-3.0-or-later

// Package taches : tâches planifiées suivies (SPEC § 80).
//
// Une tâche (sauvegarde, cron, timer…) doit tourner régulièrement et réussir.
// Deux façons de le savoir :
//   - l'agent le lit lui-même : timers systemd, conteneurs Docker ponctuels,
//     sauvegardes Proxmox VE / Backup Server (séries mirador_tache_*) ;
//   - la tâche le signale : un appel à /ping/<jeton> (curl) à la fin.
//
// Le serveur garde la liste des tâches suivies, calcule chaque minute
// l'échéance de chacune (passée = « en retard ») et écrit des séries que
// les règles TacheEnEchec / TacheEnRetard lisent.
package taches

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/durees"
	"mirador-stack/internal/server/nompbs"
)

// Sources.
const (
	SourcePing = "ping"
)

// Tache : une tâche suivie.
type Tache struct {
	ID             int64
	Cle            string
	Nom, Source    string
	Machine        string
	Periode, Marge time.Duration // Periode 0 : d'après le timer (systemd)
	Gravite        string        // warning ou critical
	Libelle        string        // nom affiché (SPEC § 89) ; vide = Nom
	// Sauvegarde (SPEC § 236) : 0 = d'après le nom et la source
	// (EstSauvegarde), 1 = oui, -1 = non (choix de l'utilisateur).
	Sauvegarde int
	CreeLe     time.Time
	Releve     Releve // ping : dernier signal (sinon rempli d'après les métriques)
}

// Releve : dernière exécution connue.
type Releve struct {
	Debut, Fin, Prochaine time.Time
	Code                  int
	Message               string
	// Détail des sauvegardes Proxmox VE (SPEC § 89), lu par l'agent.
	Stockage, Planning, Commentaire string
	VMs                             []VMReleve
	Erreurs                         []string // lignes « ERROR » (SPEC § 93)
	// Resume : chiffres des tâches Proxmox Backup Server (SPEC § 95).
	Resume []InfoReleve
	// Taille et nombre de fichiers donnés par un signal curl (octets=,
	// fichiers=, SPEC § 236) ; Avec… = faux : non donnés.
	Octets               float64
	Fichiers             int64
	AvecOctets, AvecFich bool
}

// Taille : octets écrits par la dernière exécution (VM Proxmox additionnées,
// ou valeur du signal curl) ; faux : inconnue.
func (r Releve) Taille() (float64, bool) {
	if len(r.VMs) > 0 {
		var o float64
		for _, v := range r.VMs {
			o += v.Ecrit()
		}
		return o, o > 0
	}
	return r.Octets, r.AvecOctets
}

// TailleVMs : taille de toutes les VM, à côté de ce qui a été envoyé (SPEC
// § 626). Faux dès qu'une VM réussie ne la donne pas (agent pas à jour).
func (r Releve) TailleVMs() (total float64, ok bool) {
	for _, v := range r.VMs {
		if v.OK && v.Total == 0 {
			return 0, false
		}
		total += v.Total
	}
	return total, total > 0
}

// InfoReleve : un chiffre du résumé (« Place libérée » : « 1.2 GiB »).
type InfoReleve struct{ Nom, Valeur string }

// VMReleve : une VM ou un conteneur dans la dernière sauvegarde.
type VMReleve struct {
	ID, Type, Nom, Message string
	OK                     bool
	Duree                  time.Duration
	Octets                 float64 // stable d'un jour à l'autre : sert à « taille en baisse »
	Envoye, Total          float64 // vraiment envoyé, taille de la VM (SPEC § 626) ; Total nul : inconnus
}

// Ecrit : ce que cette sauvegarde a ajouté sur le stockage.
func (v VMReleve) Ecrit() float64 {
	if v.Total > 0 {
		return v.Envoye
	}
	return v.Octets
}

// Affiche : nom à montrer (nom affiché s'il y en a un).
func (t Tache) Affiche() string {
	if t.Libelle != "" {
		return t.Libelle
	}
	return NomLisible(t.Source, t.Nom)
}

// NomLisible : nom d'une tâche tel qu'il est montré (SPEC § 421) ; le nom
// d'origine reste la clé.
func NomLisible(source, nom string) string {
	if source == "pbs" {
		return nompbs.Tache(nom)
	}
	return nom
}

// Etat : ce que l'interface affiche.
type Etat struct {
	Classe   string // ok, erreur, attention, inconnu
	Texte    string // « OK », « Échec · code 1 », « En retard de 2 j », « Durée anormale »
	Probleme bool
	Echeance time.Time // zéro : pas de vérification du retard
	// Anomalies de la dernière exécution (SPEC § 95) : durée, taille.
	Anomalies []Anomalie
}

// CleAgent : clé d'une tâche lue par l'agent.
func CleAgent(machine, source, nom string) string { return machine + "|" + source + "|" + nom }

// Fuseau : fuseau de l'interface (réglé par le paquet console). Une tâche
// quotidienne tourne à heure fixe : la nuit du passage à l'heure d'hiver, 25 h
// séparent deux exécutions.
var Fuseau = func() *time.Location { return time.UTC }

// Attendue : fin attendue de l'exécution suivante. Jamais plus tôt que la
// période : au passage à l'heure d'été, une tâche réglée sur l'heure locale
// revient après 23 h, mais une machine en UTC après 24 h, et le serveur ne
// sait pas laquelle c'est.
func Attendue(base time.Time, periode time.Duration) time.Time {
	fin := base.Add(periode)
	if periode <= time.Hour { // toutes les heures : pas de trou cette nuit-là
		return fin
	}
	// Une heure de plus : entre 2 h et 3 h, l'heure revient deux fois, la
	// tâche peut avoir tourné à la seconde.
	l := Fuseau()
	_, avant := base.In(l).Zone()
	_, apres := fin.Add(time.Hour).In(l).Zone()
	return fin.Add(time.Duration(max(avant-apres, 0)) * time.Second)
}

// Echeance : date au-delà de laquelle la tâche est en retard (zéro : pas de
// limite connue). Période réglée : dernière fin (ou suivi depuis) + période
// + marge ; sinon (timer) prochaine exécution prévue + marge.
func Echeance(t Tache, r Releve) time.Time {
	switch {
	case t.Periode > 0:
		base := r.Fin
		if base.IsZero() { // jamais vue : délai compté depuis le début du suivi
			base = t.CreeLe
		}
		return Attendue(base, t.Periode).Add(t.Marge)
	case !r.Prochaine.IsZero():
		return r.Prochaine.Add(t.Marge)
	}
	return time.Time{}
}

// Calculer : état d'une tâche à l'instant donné.
func Calculer(t Tache, r Releve, maintenant time.Time) Etat {
	e := Etat{Echeance: Echeance(t, r)}
	switch {
	case !e.Echeance.IsZero() && maintenant.After(e.Echeance):
		e.Classe, e.Probleme = "erreur", true
		e.Texte = "En retard de " + durees.Texte(maintenant.Sub(e.Echeance))
		if r.Fin.IsZero() {
			e.Texte = "Jamais reçue"
		}
	case r.Fin.IsZero():
		e.Classe, e.Texte = "inconnu", "Pas encore vue"
	case r.Code != 0:
		e.Classe, e.Probleme = "erreur", true
		e.Texte = "Échec · code " + strconv.Itoa(r.Code)
		// NAS Synology : une partie des données ou des machines manque (§ 628).
		if r.Code == 2 && (t.Source == SourceHyperBackup || t.Source == SourceActiveBackup) {
			e.Texte = "Échec partiel"
		}
		// Sauvegarde Proxmox : quelques VM seulement en échec (SPEC § 89).
		echecs := 0
		for _, v := range r.VMs {
			if !v.OK {
				echecs++
			}
		}
		if echecs > 0 && echecs < len(r.VMs) {
			e.Texte = "Échec partiel · " + strconv.Itoa(echecs) + "/" + strconv.Itoa(len(r.VMs))
		}
	default:
		e.Classe, e.Texte = "ok", "OK"
	}
	return e
}

const colonnes = `id, cle, nom, source, machine, periode, marge, gravite, cree_le, debut, fin, code, message, libelle, sauvegarde, octets, fichiers`

func scanner(sc interface{ Scan(...any) error }) (Tache, error) {
	var t Tache
	var per, marge, cree, debut, fin, fichiers int64
	var octets float64
	err := sc.Scan(&t.ID, &t.Cle, &t.Nom, &t.Source, &t.Machine, &per, &marge, &t.Gravite, &cree, &debut, &fin, &t.Releve.Code, &t.Releve.Message, &t.Libelle,
		&t.Sauvegarde, &octets, &fichiers)
	if octets >= 0 {
		t.Releve.Octets, t.Releve.AvecOctets = octets, true
	}
	if fichiers >= 0 {
		t.Releve.Fichiers, t.Releve.AvecFich = fichiers, true
	}
	t.Periode, t.Marge, t.CreeLe = time.Duration(per)*time.Second, time.Duration(marge)*time.Second, time.Unix(cree, 0)
	if debut > 0 {
		t.Releve.Debut = time.Unix(debut, 0)
	}
	if fin > 0 {
		t.Releve.Fin = time.Unix(fin, 0)
	}
	return t, err
}

// Lister : tâches suivies, par nom.
func Lister(ctx context.Context, db *sql.DB) ([]Tache, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+colonnes+` FROM taches ORDER BY nom COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }() // lecture seule
	var out []Tache
	for rows.Next() {
		t, err := scanner(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Verifier : bornes des réglages d'une tâche.
func Verifier(t Tache) error {
	var errs []error
	if n := len([]rune(strings.TrimSpace(t.Nom))); n == 0 || n > 100 {
		errs = append(errs, errors.New("nom : 1 à 100 caractères"))
	}
	if t.Periode != 0 && (t.Periode < time.Minute || t.Periode > 62*24*time.Hour) {
		errs = append(errs, errors.New("fréquence : entre 1 min et 62 jours"))
	}
	if t.Periode == 0 && t.Source != "systemd" && t.Source != "pve" {
		errs = append(errs, errors.New("fréquence attendue obligatoire (seuls les timers systemd et les sauvegardes Proxmox VE la donnent eux-mêmes)"))
	}
	if lib := strings.TrimSpace(t.Libelle); len([]rune(lib)) > 100 || strings.ContainsAny(lib, "\r\n\x00") {
		errs = append(errs, errors.New("nom affiché : 100 caractères au plus, sur une ligne"))
	}
	if t.Marge < 0 || t.Marge > 7*24*time.Hour {
		errs = append(errs, errors.New("marge : entre 0 et 7 jours"))
	}
	if t.Sauvegarde < -1 || t.Sauvegarde > 1 {
		errs = append(errs, errors.New("sauvegarde : automatique, oui ou non"))
	}
	if t.Gravite != "warning" && t.Gravite != "critical" {
		errs = append(errs, errors.New("gravité : avertissement ou critique"))
	}
	return errors.Join(errs...)
}

// Suivre : commence à suivre une tâche lue par l'agent.
func Suivre(ctx context.Context, db *sql.DB, t Tache, maintenant time.Time) error {
	if t.Source == SourcePing || t.Machine == "" {
		return errors.New("tâche d'agent : machine et source attendues")
	}
	if err := Verifier(t); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `INSERT INTO taches(cle, nom, source, machine, periode, marge, gravite, cree_le, libelle, sauvegarde) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		CleAgent(t.Machine, t.Source, t.Nom), t.Nom, t.Source, t.Machine, int64(t.Periode/time.Second), int64(t.Marge/time.Second), t.Gravite, maintenant.Unix(),
		strings.TrimSpace(t.Libelle), t.Sauvegarde)
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return errors.New("tâche déjà suivie")
	}
	return err
}

// CreerPing : nouvelle tâche signalée par curl. Renvoie le jeton en clair
// (montré une seule fois ; seul son SHA-256 est gardé).
func CreerPing(ctx context.Context, db *sql.DB, t Tache, maintenant time.Time) (string, error) {
	t.Source = SourcePing
	if err := Verifier(t); err != nil {
		return "", err
	}
	b := make([]byte, 18)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	jeton := base64.RawURLEncoding.EncodeToString(b)
	_, err := db.ExecContext(ctx, `INSERT INTO taches(cle, nom, source, machine, periode, marge, gravite, jeton, cree_le, sauvegarde)
		VALUES ('ping|' || hex(randomblob(8)), ?, 'ping', ?, ?, ?, ?, ?, ?, ?)`,
		strings.TrimSpace(t.Nom), t.Machine, int64(t.Periode/time.Second), int64(t.Marge/time.Second), t.Gravite, empreinte(jeton), maintenant.Unix(), t.Sauvegarde)
	return jeton, err
}

// NouveauJeton : remplace le jeton d'une tâche ping (l'ancien ne sert plus).
func NouveauJeton(ctx context.Context, db *sql.DB, id int64) (string, error) {
	b := make([]byte, 18)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	jeton := base64.RawURLEncoding.EncodeToString(b)
	r, err := db.ExecContext(ctx, `UPDATE taches SET jeton = ? WHERE id = ? AND source = 'ping'`, empreinte(jeton), id)
	if err != nil {
		return "", err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return "", errors.New("tâche introuvable")
	}
	return jeton, nil
}

// Modifier : nom (ping seulement), nom affiché (tâches des agents),
// fréquence, marge, gravité, « c'est une sauvegarde » (SPEC § 236).
func Modifier(ctx context.Context, db *sql.DB, t Tache) error {
	if err := Verifier(t); err != nil {
		return err
	}
	lib := strings.TrimSpace(t.Libelle)
	_, err := db.ExecContext(ctx, `UPDATE taches SET nom = CASE WHEN source = 'ping' THEN ? ELSE nom END,
		libelle = CASE WHEN source = 'ping' THEN '' ELSE ? END, periode = ?, marge = ?, gravite = ?, sauvegarde = ? WHERE id = ?`,
		strings.TrimSpace(t.Nom), lib, int64(t.Periode/time.Second), int64(t.Marge/time.Second), t.Gravite, t.Sauvegarde, t.ID)
	return err
}

// Retirer : la tâche n'est plus suivie.
func Retirer(ctx context.Context, db *sql.DB, id int64) error {
	_, err := db.ExecContext(ctx, `DELETE FROM taches WHERE id = ?`, id)
	return err
}

func empreinte(jeton string) string {
	e := sha256.Sum256([]byte(jeton))
	return hex.EncodeToString(e[:])
}

// JetonConnu : une tâche « ping » a-t-elle ce jeton ? (/log de
// Healthchecks.io, SPEC § 236 : rien n'est noté.)
func JetonConnu(ctx context.Context, db *sql.DB, jeton string) bool {
	if len(jeton) < 16 || len(jeton) > 64 {
		return false
	}
	var n int
	return db.QueryRowContext(ctx, `SELECT count(*) FROM taches WHERE jeton = ? AND source = 'ping'`, empreinte(jeton)).Scan(&n) == nil && n > 0
}

// ErrJetonInconnu : aucun ping avec ce jeton.
var ErrJetonInconnu = errors.New("jeton inconnu")

// Signal : ce qu'un appel à /ping/<jeton> annonce.
type Signal struct {
	Debut   bool          // début seulement : noté, la fin reste attendue
	Code    int           // 0 = réussie
	Duree   time.Duration // 0 : inconnue
	Message string
	// Taille et nombre de fichiers (SPEC § 236), gardés si Avec… est vrai.
	Octets                   float64
	Fichiers                 int64
	AvecOctets, AvecFichiers bool
}

// Signaler : une tâche « ping » annonce sa fin (code 0 = réussie) ou son
// début (s.Debut : seulement noté, la fin reste attendue).
func Signaler(ctx context.Context, db *sql.DB, jeton string, s Signal, maintenant time.Time) error {
	if len(jeton) < 16 || len(jeton) > 64 {
		return ErrJetonInconnu
	}
	message := s.Message
	if len(message) > 200 { // coupé sans casser un caractère accentué
		message = strings.ToValidUTF8(message[:200], "")
	}
	var r sql.Result
	var err error
	if s.Debut {
		r, err = db.ExecContext(ctx, `UPDATE taches SET debut = ? WHERE jeton = ? AND source = 'ping'`, maintenant.Unix(), empreinte(jeton))
	} else {
		d := maintenant.Add(-s.Duree).Unix()
		octets, fichiers := float64(-1), int64(-1) // -1 : non donnés
		if s.AvecOctets {
			octets = s.Octets
		}
		if s.AvecFichiers {
			fichiers = s.Fichiers
		}
		r, err = db.ExecContext(ctx, `UPDATE taches SET debut = CASE WHEN ? > 0 THEN ? WHEN debut > fin THEN debut ELSE ? END,
			fin = ?, code = ?, message = ?, octets = ?, fichiers = ? WHERE jeton = ? AND source = 'ping'`,
			int64(s.Duree), d, maintenant.Unix(), maintenant.Unix(), s.Code, message, octets, fichiers, empreinte(jeton))
	}
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return ErrJetonInconnu
	}
	return nil
}
