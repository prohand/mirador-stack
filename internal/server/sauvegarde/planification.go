// SPDX-License-Identifier: GPL-3.0-or-later

package sauvegarde

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"

	"mirador-stack/internal/server/heuresure"
	"mirador-stack/internal/server/secrets"
)

// --- Réglages (modifiables dans l'interface ; commande en attendant) ------------

const cleReglages = "sauvegarde"

// Reglages des sauvegardes.
//
// Fuseau (revue du 19/12, SPEC § 245) : avant, l'heure choisie était
// convertie en UTC à l'enregistrement, et la sauvegarde partait une heure
// plus tôt ou plus tard au changement d'heure. Vide (anciens réglages,
// défaut) : Heure est en UTC.
type Reglages struct {
	Actif     bool   `json:"actif"`            // sauvegarde planifiée chaque jour
	Heure     string `json:"heure"`            // HH:MM, dans Fuseau (UTC si vide)
	Fuseau    string `json:"fuseau,omitempty"` // fuseau de Heure (ex. Europe/Paris)
	Conserver int    `json:"conserver"`        // nombre d'archives gardées dans le dossier local
	Metriques bool   `json:"metriques"`        // inclure les métriques (volumineux)
	Logs      bool   `json:"logs"`             // inclure les logs (volumineux)
	SFTP      *SFTP  `json:"sftp,omitempty"`
	S3        *S3    `json:"s3,omitempty"`
}

// ReglagesDefaut : chaque nuit, configuration seule, 14 archives gardées.
func ReglagesDefaut() Reglages {
	return Reglages{Actif: true, Heure: "02:43", Conserver: 14}
}

var reHeure = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// Valider vérifie les réglages.
func (r Reglages) Valider() error {
	var errs []error
	if !reHeure.MatchString(r.Heure) {
		errs = append(errs, fmt.Errorf("heure %q invalide (HH:MM)", r.Heure))
	}
	if r.Fuseau != "" {
		if _, err := time.LoadLocation(r.Fuseau); err != nil {
			errs = append(errs, fmt.Errorf("fuseau %q inconnu", r.Fuseau))
		}
	}
	if r.Conserver < 1 || r.Conserver > 365 {
		errs = append(errs, errors.New("conserver : entre 1 et 365 archives"))
	}
	if r.SFTP != nil {
		errs = append(errs, r.SFTP.valider())
	}
	if r.S3 != nil {
		errs = append(errs, r.S3.valider())
	}
	return errors.Join(errs...)
}

// Lieu : fuseau de l'heure (UTC si vide ou inconnu).
func (r Reglages) Lieu() *time.Location {
	if r.Fuseau != "" {
		if l, err := time.LoadLocation(r.Fuseau); err == nil {
			return l
		}
	}
	return time.UTC
}

// Prevue : heure de la sauvegarde du jour de t (jour pris dans le fuseau
// des réglages). Heure qui n'existe pas ce jour-là (passage à l'heure
// d'été) : décalée d'autant, comme le fait time.Date.
func (r Reglages) Prevue(t time.Time) time.Time {
	h, err := time.Parse("15:04", r.Heure)
	if err != nil {
		return time.Time{}
	}
	l := r.Lieu()
	j := t.In(l)
	return time.Date(j.Year(), j.Month(), j.Day(), h.Hour(), h.Minute(), 0, 0, l)
}

// Prochaine : prochaine sauvegarde planifiée après t (zéro : heure illisible).
func (r Reglages) Prochaine(t time.Time) time.Time {
	p := r.Prevue(t)
	if p.IsZero() {
		return p
	}
	if !p.After(t) {
		// Midi le lendemain, puis l'heure réglée : celle d'aujourd'hui a pu être
		// décalée par le passage à l'heure d'été.
		j := p.In(r.Lieu())
		p = r.Prevue(time.Date(j.Year(), j.Month(), j.Day()+1, 12, 0, 0, 0, r.Lieu()))
	}
	return p
}

// LireReglages : réglages en base, ou les défauts.
func LireReglages(ctx context.Context, db *sql.DB) (Reglages, error) {
	r := ReglagesDefaut()
	var v string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleReglages).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	dec := json.NewDecoder(strings.NewReader(v))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return r, fmt.Errorf("réglages de sauvegarde abîmés en base : %w", err)
	}
	return r, nil
}

// EcrireReglages enregistre des réglages déjà vérifiés et dont les secrets
// sont chiffrés (voir ChiffrerSecrets), avec une ligne d'audit sans secret.
func EcrireReglages(ctx context.Context, db *sql.DB, r Reglages, qui string, maintenant time.Time) error {
	if err := r.Valider(); err != nil {
		return err
	}
	brut, err := json.Marshal(r)
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	if _, err := tx.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, ?)
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le, modifie_par = excluded.modifie_par`,
		cleReglages, string(brut), maintenant.Unix(), qui); err != nil {
		return err
	}
	masque, _ := json.Marshal(r.Masques())
	if _, err := tx.ExecContext(ctx, `INSERT INTO audit(le, qui, action, objet, apres) VALUES (?, ?, 'reglages_sauvegarde', 'sauvegarde', ?)`,
		maintenant.Unix(), qui, string(masque)); err != nil {
		return err
	}
	return tx.Commit()
}

// Masques : copie sans aucun secret (affichage, audit).
func (r Reglages) Masques() Reglages {
	m := r
	if r.SFTP != nil {
		s := *r.SFTP
		if s.CleSSH != "" {
			s.CleSSH = "***"
		}
		m.SFTP = &s
	}
	if r.S3 != nil {
		s := *r.S3
		if s.Secret != "" {
			s.Secret = "***"
		}
		m.S3 = &s
	}
	return m
}

// --- Historique (sert aussi à l'alerte) --------------------------------------------

// Execution : une ligne de la table sauvegardes.
type Execution struct {
	ID                                     int64
	DemandeeLe, Debut, Fin, Taille         int64
	Statut, Origine, Fichier, Destinations string
	Erreur                                 string
	Metriques, Logs                        bool
}

// Demander dépose une demande de sauvegarde ; le serveur l'exécute.
func Demander(ctx context.Context, db *sql.DB, origine string, metriques, logs bool, maintenant time.Time) (int64, error) {
	res, err := db.ExecContext(ctx, `INSERT INTO sauvegardes(demandee_le, origine, metriques, logs) VALUES (?, ?, ?, ?)`,
		maintenant.Unix(), origine, metriques, logs)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

const colonnes = `id, demandee_le, debut, fin, taille, statut, origine, fichier, destinations, erreur, metriques, logs`

func scanner(s interface{ Scan(...any) error }) (Execution, error) {
	var e Execution
	err := s.Scan(&e.ID, &e.DemandeeLe, &e.Debut, &e.Fin, &e.Taille, &e.Statut, &e.Origine, &e.Fichier,
		&e.Destinations, &e.Erreur, &e.Metriques, &e.Logs)
	return e, err
}

// Etat d'une sauvegarde.
func Etat(ctx context.Context, db *sql.DB, id int64) (Execution, error) {
	return scanner(db.QueryRowContext(ctx, `SELECT `+colonnes+` FROM sauvegardes WHERE id = ?`, id))
}

// Historique : les n dernières sauvegardes, la plus récente d'abord.
func Historique(ctx context.Context, db *sql.DB, n int) ([]Execution, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+colonnes+` FROM sauvegardes ORDER BY id DESC LIMIT ?`, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Execution
	for rows.Next() {
		e, err := scanner(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// DerniereReussie : la plus récente sauvegarde réussie (ok = false s'il n'y
// en a aucune). Une date dans le futur (l'heure du serveur a été fausse) ne
// compte pas : elle faisait taire l'alerte jusqu'à cette date. Sert à l'alerte « sauvegarde trop ancienne » (étape 4).
func DerniereReussie(ctx context.Context, db *sql.DB) (Execution, bool, error) {
	e, err := scanner(db.QueryRowContext(ctx, `SELECT `+colonnes+` FROM sauvegardes WHERE statut = 'ok' AND fin <= ?
		ORDER BY fin DESC LIMIT 1`, heuresure.Maintenant().Add(time.Minute).Unix()))
	if errors.Is(err, sql.ErrNoRows) {
		return e, false, nil
	}
	return e, err == nil, err
}

// --- Planificateur (dans le serveur) -------------------------------------------------

// Planificateur exécute les demandes et la sauvegarde quotidienne.
type Planificateur struct {
	Sources    Sources
	Cle        []byte
	Version    string
	Journal    *slog.Logger
	Maintenant func() time.Time
	// ApresChange : sauvegarde commencée, finie ou relue (pages ouvertes,
	// SPEC § 527). Peut être nil.
	ApresChange func()

	mu       sync.Mutex // une sauvegarde à la fois
	pasAvant time.Time  // relecture remise à plus tard
}

// RythmePlanificateur : intervalle entre deux tours (modifiable dans les tests).
var RythmePlanificateur = 15 * time.Second

// Boucle : un tour toutes les 15 s jusqu'à l'arrêt. Au démarrage, une
// sauvegarde restée « en cours » (arrêt brutal) est notée en échec.
func (p *Planificateur) Boucle(ctx context.Context) {
	if p.Maintenant == nil {
		p.Maintenant = heuresure.Maintenant
	}
	if _, err := p.Sources.DB.ExecContext(ctx, `UPDATE sauvegardes SET statut = 'echec', fin = ?, erreur = 'interrompue (arrêt du serveur)'
		WHERE statut = 'en_cours'`, p.Maintenant().Unix()); err != nil {
		p.Journal.Error("sauvegardes interrompues", "erreur", err)
	}
	t := time.NewTicker(RythmePlanificateur)
	defer t.Stop()
	for {
		if err := p.Tour(ctx); err != nil {
			p.Journal.Error("sauvegarde", "erreur", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// prevenir : la sauvegarde commence, finit ou vient d'être relue.
func (p *Planificateur) prevenir() {
	if p.ApresChange != nil {
		p.ApresChange()
	}
}

// Tour : ajoute la sauvegarde quotidienne si elle est due, puis exécute la
// plus ancienne demande en attente.
// dureeMaxSauvegarde : au-delà, la sauvegarde est abandonnée (échec noté).
const dureeMaxSauvegarde = 2 * time.Hour

func (p *Planificateur) Tour(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	db := p.Sources.DB
	r, err := LireReglages(ctx, db)
	if err != nil {
		return err
	}
	maintenant := p.Maintenant().UTC()
	if r.Actif {
		prevue := r.Prevue(maintenant)
		if !prevue.IsZero() && maintenant.Before(prevue) {
			prevue = p.veilleManquee(ctx, r, maintenant, prevue)
		}
		if !prevue.IsZero() && !maintenant.Before(prevue) {
			var n int
			if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sauvegardes WHERE origine = 'planifiee' AND demandee_le BETWEEN ? AND ?`,
				prevue.Unix(), maintenant.Unix()).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				if _, err := Demander(ctx, db, "planifiee", r.Metriques, r.Logs, maintenant); err != nil {
					return err
				}
			}
		}
	}
	e, err := scanner(db.QueryRowContext(ctx, `SELECT `+colonnes+` FROM sauvegardes WHERE statut = 'demandee' ORDER BY id LIMIT 1`))
	if errors.Is(err, sql.ErrNoRows) {
		return p.relireSiDue(ctx, false)
	}
	if err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `UPDATE sauvegardes SET statut = 'en_cours', debut = ? WHERE id = ?`, maintenant.Unix(), e.ID); err != nil {
		return err
	}
	p.prevenir()
	// Durée bornée : une destination figée ne bloque pas les sauvegardes
	// suivantes ni l'arrêt du serveur.
	ctxS, annuler := context.WithTimeout(ctx, dureeMaxSauvegarde)
	chemin, taille, destinations, errS := p.executer(ctxS, e, r)
	annuler()
	statut, msg := "ok", ""
	if errS != nil {
		statut, msg = "echec", tronquer(errS.Error(), 500)
		p.Journal.Error("sauvegarde en échec", "id", e.ID, "erreur", errS)
	} else {
		p.Journal.Info("sauvegarde faite", "id", e.ID, "fichier", chemin, "taille", FormatTaille(taille), "destinations", destinations)
	}
	_, err = db.ExecContext(ctx, `UPDATE sauvegardes SET statut = ?, fin = ?, fichier = ?, taille = ?, destinations = ?, erreur = ? WHERE id = ?`,
		statut, p.Maintenant().Unix(), chemin, taille, destinations, msg, e.ID)
	p.prevenir()
	if err != nil || errS != nil && chemin == "" {
		return err
	}
	return errors.Join(p.relireSiDue(ctx, true), p.relireDistantes(ctx, r))
}

// veilleManquee : la sauvegarde d'hier, si le serveur était arrêté ou occupé
// de son heure jusqu'à minuit (heure réglée à 23:50, arrêt de 23:49 à 00:05) :
// elle est faite au retour (SPEC § 625). Rien si aucune sauvegarde planifiée
// n'existait avant elle, ou si les réglages ont changé depuis.
func (p *Planificateur) veilleManquee(ctx context.Context, r Reglages, maintenant, prevue time.Time) time.Time {
	j := prevue.In(r.Lieu())
	hier := r.Prevue(time.Date(j.Year(), j.Month(), j.Day()-1, 12, 0, 0, 0, r.Lieu()))
	var avant, depuis bool
	if p.Sources.DB.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM sauvegardes WHERE origine = 'planifiee' AND demandee_le < ?1),
		EXISTS(SELECT 1 FROM sauvegardes WHERE origine = 'planifiee' AND demandee_le BETWEEN ?1 AND ?3)
			OR EXISTS(SELECT 1 FROM reglages WHERE cle = ?2 AND modifie_le >= ?1)`, hier.Unix(), cleReglages, maintenant.Unix()).Scan(&avant, &depuis) != nil ||
		!avant || depuis || maintenant.Before(hier) {
		return prevue
	}
	return hier
}

// executer : archive locale, copies vers les destinations distantes, rétention.
// Une copie distante en échec fait échouer la sauvegarde (l'alerte le dira),
// mais l'archive locale est gardée.
//
// Revue du 29/11 (S6) : avant de commencer, la rétention locale est
// appliquée à « conserver − 1 » (jamais moins d'une archive : la dernière
// réussie reste), pour ne pas monter à conserver + 1 archives sur le
// disque ; puis la place libre est contrôlée (VerifierPlace).
func (p *Planificateur) executer(ctx context.Context, e Execution, r Reglages) (string, int64, string, error) {
	archives := DossierArchives(p.Sources.Dossier)
	if err := os.MkdirAll(archives, 0o700); err != nil {
		return "", 0, "", err
	}
	if sup, err := Retention(archives, max(r.Conserver-1, 1)); err != nil {
		p.Journal.Warn("rétention locale avant sauvegarde", "erreur", err)
	} else if len(sup) > 0 {
		p.Journal.Info("archives anciennes supprimées avant la sauvegarde", "archives", sup)
	}
	if err := VerifierPlace(archives); err != nil {
		return "", 0, "", err
	}
	chemin, man, err := Sauvegarder(ctx, p.Sources, Options{Cle: p.Cle, Metriques: e.Metriques, Logs: e.Logs,
		Version: p.Version, Maintenant: p.Maintenant})
	if err != nil {
		return "", 0, "", err
	}
	_ = man
	var taille int64
	if a, err := Lister(DossierArchives(p.Sources.Dossier)); err == nil {
		for _, x := range a {
			if x.Chemin == chemin {
				taille = x.Taille
			}
		}
	}
	destinations := []string{"locale"}
	var errs []error
	for _, d := range p.distantes(r) {
		if err := d.Envoyer(ctx, chemin, r.Conserver); err != nil {
			errs = append(errs, fmt.Errorf("%s : %w", d.Nom(), err))
			continue
		}
		destinations = append(destinations, d.Nom())
	}
	if _, err := Retention(DossierArchives(p.Sources.Dossier), r.Conserver); err != nil {
		errs = append(errs, fmt.Errorf("rétention locale : %w", err))
	}
	return chemin, taille, strings.Join(destinations, ", "), errors.Join(errs...)
}

// distantes : destinations configurées (SFTP, S3), secrets déchiffrés ici.
func (p *Planificateur) distantes(r Reglages) []Destination {
	var out []Destination
	if r.SFTP != nil {
		out = append(out, &destinationSFTP{r: *r.SFTP, cle: p.Cle})
	}
	if r.S3 != nil {
		out = append(out, &destinationS3{r: *r.S3, cle: p.Cle})
	}
	return out
}

// Destination distante d'une archive.
type Destination interface {
	Nom() string
	Envoyer(ctx context.Context, chemin string, conserver int) error
	// Ouvrir : copie déjà envoyée et sa taille (−1 : pas annoncée).
	Ouvrir(ctx context.Context, archive string) (io.ReadCloser, int64, error)
}

func tronquer(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) { // pas au milieu d'un « é »
		n--
	}
	return s[:n]
}

// PreparerSecrets chiffre les secrets donnés en clair dans de nouveaux
// réglages. « *** » ou vide = garder la valeur déjà enregistrée (on peut donc
// renvoyer les réglages affichés, masqués, sans retaper les secrets).
func PreparerSecrets(nouveaux, anciens Reglages, cle []byte) (Reglages, error) {
	r := nouveaux
	garder := func(v, ancien string) (string, bool) {
		if v == "" || v == "***" {
			return ancien, true
		}
		return v, secrets.EstChiffre(v)
	}
	if r.SFTP != nil {
		s := *r.SFTP
		ancien := ""
		if anciens.SFTP != nil {
			ancien = anciens.SFTP.CleSSH
		}
		v, deja := garder(s.CleSSH, ancien)
		if !deja {
			if _, err := ssh.ParsePrivateKey([]byte(v)); err != nil {
				return r, errors.New("sftp.cle_ssh : clé privée OpenSSH sans phrase de passe attendue")
			}
			var err error
			if v, err = secrets.Chiffrer(cle, UsageCleSSH, v); err != nil {
				return r, err
			}
		}
		s.CleSSH = v
		r.SFTP = &s
	}
	if r.S3 != nil {
		s := *r.S3
		ancien := ""
		if anciens.S3 != nil {
			ancien = anciens.S3.Secret
		}
		v, deja := garder(s.Secret, ancien)
		if !deja {
			var err error
			if v, err = secrets.Chiffrer(cle, UsageSecretS3, v); err != nil {
				return r, err
			}
		}
		s.Secret = v
		r.S3 = &s
	}
	return r, nil
}
