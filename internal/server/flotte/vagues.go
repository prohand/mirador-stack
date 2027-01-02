// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

// Déploiement d'une version par vagues (SPEC § 141, maquette validée le
// 27/11) : machine d'essai, puis un groupe, puis un site, puis tout le parc.
// Chaque vague attend que la précédente soit saine : toutes ses machines
// (hors muettes) dans la version, aucun échec, pendant 30 minutes. Un échec
// met le déploiement en pause. Une vague = la version assignée à ses
// machines (version propre) ; la dernière, « tout le parc », assigne la
// version du parc et retire les versions propres posées par les vagues.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

const cleVagues = "maj.vagues"

// cleVaguesPosees : versions propres laissées sur des machines par les vagues
// d'un déploiement arrêté (numéro de machine → version). Sans cette liste, le
// déploiement suivant les prendrait pour un choix de l'administrateur.
const cleVaguesPosees = "maj.vagues_posees"

// verrouVagues : un clic (pause, arrêt) et le passage de chaque minute lisent
// puis réécrivent le même réglage ; l'un effaçait le changement de l'autre.
var verrouVagues sync.Mutex

// SanteVague : durée sans échec, vague entière à jour, avant la suivante.
const SanteVague = 30 * time.Minute

// muetteVague : une machine muette depuis plus longtemps ne bloque pas.
const muetteVague = 10 * time.Minute

// raisonMuette : pause quand aucune machine de la vague ne répond.
const raisonMuette = "aucune machine de la vague à jour et en ligne : version pas éprouvée (« Reprendre » continue quand même)"

// raisonVide : pause quand la vague n'a plus de machine (supprimée, passée
// dans un autre groupe…). Avant (revue du 25/12), une vague vide comptait
// comme saine et la suivante partait sans que rien ait été éprouvé.
const raisonVide = "aucune machine dans la vague : version pas éprouvée (« Reprendre » continue quand même)"

// raisonHorsCompte : pause quand la vague n'a que des machines laissées de côté.
const raisonHorsCompte = "aucune machine à mettre à jour dans la vague (version fixée à la main, ou pas de programme pour elles) : version pas éprouvée (« Reprendre » continue quand même)"

// Vague : une étape du déploiement.
type Vague struct {
	Genre  string `json:"genre"`  // machine, groupe, site, tout
	Valeur string `json:"valeur"` // nom de la machine, du groupe ou du site
	Lancee int64  `json:"lancee"` // version assignée (0 : pas encore)
	Saine  int64  `json:"saine"`  // à jour sans échec depuis (0 : pas encore)
	// Passee : continuer même si aucune machine ne répond (« Reprendre »).
	Passee bool `json:"passee,omitempty"`
}

// Titre : « Machine d'essai : par-042 », « Groupe « test » », « Tout le parc ».
func (v Vague) Titre() string {
	switch v.Genre {
	case "machine":
		return "Machine d'essai · " + v.Valeur
	case "groupe":
		return "Groupe « " + v.Valeur + " »"
	case "site":
		return "Site " + v.Valeur
	}
	return "Tout le parc"
}

// Deploiement : version déployée par vagues.
type Deploiement struct {
	Version string  `json:"version"`
	Vagues  []Vague `json:"vagues"`
	Pause   bool    `json:"pause"`
	Raison  string  `json:"raison,omitempty"` // pourquoi en pause
	Fini    bool    `json:"fini"`
	Par     string  `json:"par"`
	Debut   int64   `json:"debut"`
	// Posees : versions propres venues d'un déploiement d'avant (voir
	// cleVaguesPosees) ; elles ne comptent pas comme fixées à la main.
	Posees map[int64]string `json:"posees,omitempty"`

	// binaires : « produit/architecture » publiés pour cette version, relus à
	// chaque lecture (un programme publié plus tard compte aussitôt). nil :
	// inconnus, aucune machine n'est écartée.
	binaires map[string]bool
}

// fixee : l'administrateur a donné une autre version à cette machine. Les
// vagues n'y touchent pas.
func (d *Deploiement) fixee(m InfoMachine) bool {
	return m.VersionCible != "" && m.VersionCible != d.Version && m.VersionCible != d.Posees[m.ID]
}

// sansProgramme : rien à proposer à cette machine dans cette version :
// Windows et FreeBSD (pas de mise à jour automatique), architecture ou
// collecteur sans programme publié. Architecture pas encore annoncée : comptée.
func (d *Deploiement) sansProgramme(m InfoMachine) bool {
	if m.Systeme() != "linux" {
		return true
	}
	return d.binaires != nil && m.Architecture != "" && !d.binaires[cleBinaire(ProduitDe(m.Type), m.Architecture)]
}

func cleBinaire(produit, arch string) string { return produit + "/" + arch }

// aServir : la vague doit-elle donner la version à cette machine ?
func (d *Deploiement) aServir(v Vague, m InfoMachine) bool {
	return concernee(m) && membre(v, m) && m.Version != d.Version && !d.sansProgramme(m)
}

// EtatVague : avancement d'une vague (affichage).
type EtatVague struct {
	Vague
	Total, AJour, Echecs, Muettes int
	Repondent                     int  // à jour ET en ligne (la version marche)
	EnCours                       bool // vague lancée et pas encore saine
	Pct                           int
	// Hors du compte, laissées telles quelles (noms) : version fixée à la main,
	// ou pas de programme pour elles. Déjà dans la version : comptées.
	Fixees, SansProgramme []string
}

// LireDeploiement : déploiement enregistré (nil : aucun).
func LireDeploiement(ctx context.Context, db *sql.DB) (*Deploiement, error) {
	var v string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleVagues).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var d Deploiement
	if err := json.Unmarshal([]byte(v), &d); err != nil {
		return nil, err
	}
	if d.binaires, err = binairesPublies(ctx, db, d.Version); err != nil {
		return nil, err
	}
	return &d, nil
}

// binairesPublies : « produit/architecture » publiés pour une version.
func binairesPublies(ctx context.Context, db *sql.DB, version string) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, `SELECT produit, architecture FROM versions_binaires WHERE version = ?`, version)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var produit, arch string
		if err := rows.Scan(&produit, &arch); err != nil {
			return nil, err
		}
		out[cleBinaire(produit, arch)] = true
	}
	return out, rows.Err()
}

// versionsPosees : versions propres laissées par les déploiements d'avant, et
// par l'actuel s'il y en a un. Seulement celles que les machines ont encore.
func versionsPosees(ctx context.Context, db *sql.DB) (map[int64]string, error) {
	var v string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleVaguesPosees).Scan(&v)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	avant := map[int64]string{}
	_ = json.Unmarshal([]byte(v), &avant) // abîmé : repart de rien
	d, err := LireDeploiement(ctx, db)
	if err != nil {
		d = nil // illisible : il doit rester possible de l'arrêter ou d'en lancer un autre
	}
	ms, err := ListerMachines(ctx, db)
	if err != nil {
		return nil, err
	}
	out := map[int64]string{}
	for _, m := range ms {
		if m.VersionCible == "" {
			continue
		}
		posee := avant[m.ID] == m.VersionCible
		if d != nil {
			posee = posee || d.Posees[m.ID] == m.VersionCible
			for _, v := range d.Vagues {
				posee = posee || v.Lancee > 0 && m.VersionCible == d.Version && membre(v, m)
			}
		}
		if posee {
			out[m.ID] = m.VersionCible
		}
	}
	return out, nil
}

func ecrireVersionsPosees(ctx context.Context, db *sql.DB, posees map[int64]string, qui string, t time.Time) error {
	b, err := json.Marshal(posees)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, ?)
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le, modifie_par = excluded.modifie_par`,
		cleVaguesPosees, string(b), t.Unix(), qui)
	return err
}

func ecrireDeploiement(ctx context.Context, db *sql.DB, d *Deploiement, qui, action string, t time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	if d == nil {
		_, err = tx.ExecContext(ctx, `DELETE FROM reglages WHERE cle = ?`, cleVagues)
	} else {
		b, _ := json.Marshal(d)
		_, err = tx.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, ?)
			ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le, modifie_par = excluded.modifie_par`,
			cleVagues, string(b), t.Unix(), qui)
	}
	if err != nil {
		return err
	}
	if action != "" {
		version := ""
		if d != nil {
			version = d.Version
		}
		if err := audit(ctx, tx, t.Unix(), qui, action, "vagues", "", version, ""); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// LancerDeploiement : nouvelle version par vagues (la première est lancée
// tout de suite). vagues : dans l'ordre ; « tout le parc » est ajouté à la
// fin s'il manque.
func LancerDeploiement(ctx context.Context, db *sql.DB, version string, vagues []Vague, qui string, t time.Time) error {
	verrouVagues.Lock()
	defer verrouVagues.Unlock()
	if !formatVersionPubliee.MatchString(version) {
		return fmt.Errorf("version %q invalide", version)
	}
	binaires, err := binairesPublies(ctx, db, version)
	if err != nil {
		return err
	}
	if len(binaires) == 0 {
		return fmt.Errorf("version %s non publiée", version)
	}
	var garde []Vague
	for _, v := range vagues {
		v.Valeur = strings.TrimSpace(v.Valeur)
		switch {
		case v.Genre == "tout":
		case (v.Genre == "machine" || v.Genre == "groupe" || v.Genre == "site") && v.Valeur != "" && len(v.Valeur) <= 100:
		default:
			continue
		}
		v.Lancee, v.Saine = 0, 0
		if v.Genre != "tout" {
			garde = append(garde, v)
		}
	}
	garde = append(garde, Vague{Genre: "tout"})
	posees, err := versionsPosees(ctx, db)
	if err != nil {
		return err
	}
	d := &Deploiement{Version: version, Vagues: garde, Par: qui, Debut: t.Unix(), Posees: posees, binaires: binaires}
	if err := lancerVague(ctx, db, d, 0, qui, t); err != nil {
		return err
	}
	return ecrireDeploiement(ctx, db, d, qui, "vagues_lancees", t)
}

// membre : la machine fait-elle partie de la vague ?
func membre(v Vague, m InfoMachine) bool {
	switch v.Genre {
	case "machine":
		return m.Nom == v.Valeur
	case "groupe":
		return strings.EqualFold(m.Groupe, v.Valeur)
	case "site":
		return strings.EqualFold(m.Site, v.Valeur)
	}
	return true
}

// concernee : machine approuvée qui reçoit des mises à jour (agent ou
// collecteur ; pas les équipements sans version).
func concernee(m InfoMachine) bool { return m.Statut == "approuvee" && m.Version != "" }

func lancerVague(ctx context.Context, db *sql.DB, d *Deploiement, i int, qui string, t time.Time) error {
	v := &d.Vagues[i]
	if v.Genre == "tout" {
		if err := DefinirCible(ctx, db, 0, d.Version, qui, t); err != nil {
			return err
		}
		// Versions propres posées par les vagues, celles-ci ou celles d'un
		// déploiement arrêté : retirées (les machines suivent de nouveau la
		// version du parc).
		if _, err := db.ExecContext(ctx, `UPDATE machines SET version_cible = '' WHERE version_cible = ?`, d.Version); err != nil {
			return err
		}
		for id, version := range d.Posees {
			if _, err := db.ExecContext(ctx, `UPDATE machines SET version_cible = '' WHERE id = ? AND version_cible = ?`, id, version); err != nil {
				return err
			}
		}
	} else {
		ms, err := ListerMachines(ctx, db)
		if err != nil {
			return err
		}
		for _, m := range ms {
			// La machine d'essai est choisie par son nom : ce choix remplace
			// une version fixée avant.
			if d.aServir(*v, m) && (v.Genre == "machine" || !d.fixee(m)) {
				if err := DefinirCible(ctx, db, m.ID, d.Version, qui, t); err != nil {
					return err
				}
			}
		}
	}
	v.Lancee, v.Saine = t.Unix(), 0
	return nil
}

// servirArrivees : machines arrivées dans une vague déjà lancée (ajoutées,
// changées de groupe ou de site, programme publié depuis). Elles étaient
// comptées sans jamais recevoir la version, et le déploiement attendait sans fin.
func servirArrivees(ctx context.Context, db *sql.DB, d *Deploiement, cour int, ms []InfoMachine, t time.Time) error {
	if d.Vagues[cour].Genre == "tout" {
		return nil // elles suivent la version du parc
	}
	for _, m := range ms {
		for _, v := range d.Vagues[:cour+1] {
			if v.Lancee == 0 || m.VersionCible == d.Version || d.fixee(m) || !d.aServir(v, m) {
				continue
			}
			if err := DefinirCible(ctx, db, m.ID, d.Version, "mirador", t); err != nil {
				return err
			}
			break
		}
	}
	return nil
}

// reVersionEchec : version au début d'un échec (« 0.7.0 : raison »).
var reVersionEchec = regexp.MustCompile(`^v?(\d+\.\d+\.\d+\S*) : `)

// echecDe : l'échec annoncé par l'agent compte-t-il pour cette version ?
// L'agent garde et renvoie son dernier échec : celui d'une version
// d'avant mettait le déploiement de la version corrigée en pause dès la
// première minute (revue du 22/12, SPEC § 285). Un échec sans version
// (« signature refusée ») compte toujours.
func echecDe(echec, version string) bool {
	if echec == "" {
		return false
	}
	v := reVersionEchec.FindStringSubmatch(echec)
	return v == nil || v[1] == strings.TrimPrefix(version, "v")
}

// EtatsVagues : avancement de chaque vague.
func EtatsVagues(d *Deploiement, ms []InfoMachine, t time.Time) []EtatVague {
	out := make([]EtatVague, len(d.Vagues))
	for i, v := range d.Vagues {
		e := EtatVague{Vague: v}
		for _, m := range ms {
			if !concernee(m) || !membre(v, m) {
				continue
			}
			if m.Version != d.Version {
				if d.sansProgramme(m) {
					e.SansProgramme = append(e.SansProgramme, m.Nom)
					continue
				}
				if d.fixee(m) {
					e.Fixees = append(e.Fixees, m.Nom)
					continue
				}
			}
			e.Total++
			switch {
			case m.Version == d.Version:
				e.AJour++
				if t.Sub(time.Unix(m.BattementLe, 0)) <= muetteVague {
					e.Repondent++
				}
			case echecDe(m.MajEchec, d.Version):
				e.Echecs++
			case t.Sub(time.Unix(m.BattementLe, 0)) > muetteVague:
				e.Muettes++
			}
		}
		if e.Total > 0 {
			e.Pct = e.AJour * 100 / e.Total
		}
		e.EnCours = v.Lancee > 0 && v.Saine == 0
		out[i] = e
	}
	return out
}

// AvancerDeploiement : appelé chaque minute. Met en pause sur un échec,
// note la santé de la vague en cours, lance la suivante après SanteVague.
// Renvoie un message à journaliser ("" : rien de nouveau).
func AvancerDeploiement(ctx context.Context, db *sql.DB, t time.Time) (string, error) {
	verrouVagues.Lock()
	defer verrouVagues.Unlock()
	d, err := LireDeploiement(ctx, db)
	if err != nil || d == nil || d.Pause || d.Fini {
		return "", err
	}
	ms, err := ListerMachines(ctx, db)
	if err != nil {
		return "", err
	}
	etats := EtatsVagues(d, ms, t)
	cour := -1
	for i, v := range d.Vagues {
		if v.Lancee > 0 {
			cour = i
		}
	}
	if cour < 0 {
		return "", nil
	}
	e := etats[cour]
	switch {
	case e.Echecs > 0:
		d.Pause, d.Raison = true, fmt.Sprintf("%d %s dans la vague « %s »", e.Echecs, map[bool]string{true: "échec", false: "échecs"}[e.Echecs == 1], e.Titre())
		return "déploiement " + d.Version + " en pause : " + d.Raison, ecrireDeploiement(ctx, db, d, "mirador", "vagues_pause", t)
	case e.Total == 0 && d.Vagues[cour].Genre != "tout" && !d.Vagues[cour].Passee:
		d.Pause, d.Raison = true, raisonVide
		if len(e.Fixees)+len(e.SansProgramme) > 0 {
			d.Raison = raisonHorsCompte
		}
		d.Vagues[cour].Saine = 0
		return "déploiement " + d.Version + " en pause : " + d.Raison, ecrireDeploiement(ctx, db, d, "mirador", "vagues_pause", t)
	case e.AJour+e.Muettes < e.Total:
		return "", servirArrivees(ctx, db, d, cour, ms, t) // pas encore tout à jour
	case d.Vagues[cour].Saine == 0:
		d.Vagues[cour].Saine = t.Unix()
		return "", ecrireDeploiement(ctx, db, d, "mirador", "", t)
	case t.Sub(time.Unix(d.Vagues[cour].Saine, 0)) < SanteVague:
		return "", nil
	case e.Repondent == 0 && e.Total > 0 && cour < len(d.Vagues)-1 && !d.Vagues[cour].Passee:
		// Personne n'a prouvé que la version marche : machine d'essai morte
		// avec la mise à jour, ou éteinte. Avant, la vague suivante partait
		// quand même (SPEC § 274). « Reprendre » passe outre.
		d.Pause, d.Raison = true, raisonMuette
		d.Vagues[cour].Saine = 0
		return "déploiement " + d.Version + " en pause : " + d.Raison, ecrireDeploiement(ctx, db, d, "mirador", "vagues_pause", t)
	case cour == len(d.Vagues)-1:
		d.Fini = true
		return "déploiement " + d.Version + " terminé", ecrireDeploiement(ctx, db, d, "mirador", "vagues_fini", t)
	}
	if err := lancerVague(ctx, db, d, cour+1, "mirador", t); err != nil {
		return "", err
	}
	return "déploiement " + d.Version + " : vague « " + d.Vagues[cour+1].Titre() + " » lancée", ecrireDeploiement(ctx, db, d, "mirador", "vagues_suivante", t)
}

// PauseDeploiement : pause (vrai) ou reprise (faux) par l'administrateur.
func PauseDeploiement(ctx context.Context, db *sql.DB, pause bool, qui string, t time.Time) error {
	verrouVagues.Lock()
	defer verrouVagues.Unlock()
	d, err := LireDeploiement(ctx, db)
	if err != nil {
		return err
	}
	if d == nil || d.Fini {
		return errors.New("aucun déploiement en cours")
	}
	if !pause && (d.Raison == raisonMuette || d.Raison == raisonVide || d.Raison == raisonHorsCompte) { // l'administrateur passe outre
		for i := len(d.Vagues) - 1; i >= 0; i-- {
			if d.Vagues[i].Lancee > 0 {
				d.Vagues[i].Passee = true
				break
			}
		}
	}
	d.Pause, d.Raison = pause, ""
	action := "vagues_reprise"
	if pause {
		action, d.Raison = "vagues_pause", "mis en pause par "+qui
	}
	return ecrireDeploiement(ctx, db, d, qui, action, t)
}

// ArreterDeploiement : oublie le déploiement (les versions déjà assignées
// restent : la page des mises à jour permet de les changer).
func ArreterDeploiement(ctx context.Context, db *sql.DB, qui string, t time.Time) error {
	verrouVagues.Lock()
	defer verrouVagues.Unlock()
	posees, err := versionsPosees(ctx, db)
	if err == nil {
		err = ecrireVersionsPosees(ctx, db, posees, qui, t)
	}
	if err != nil {
		return err
	}
	return ecrireDeploiement(ctx, db, nil, qui, "vagues_arret", t)
}

// RenommerVagues : le déploiement suit une machine, un groupe ou un site
// renommé (genre : « machine », « groupe » ou « site »), dans la même
// transaction que le renommage. À la suppression d'une machine, rien à
// faire : sa vague vide met le déploiement en pause.
func RenommerVagues(ctx context.Context, tx *sql.Tx, genre, ancien, nouveau string) error {
	return reecrireReglage(ctx, tx, cleVagues, func(d *Deploiement) bool {
		change := false
		for i := range d.Vagues {
			if v := &d.Vagues[i]; v.Genre == genre && (v.Valeur == ancien || genre != "machine" && strings.EqualFold(v.Valeur, ancien)) {
				v.Valeur, change = nouveau, true
			}
		}
		return change
	})
}
