// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// Accès à la base : règles, compteurs de modification, historique.

// execer : *sql.DB ou *sql.Tx.
type execer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// LireGeneration renvoie le compteur de modification d'une table (0 si jamais
// modifiée).
func LireGeneration(ctx context.Context, db *sql.DB, nom string) (int64, error) {
	var v int64
	err := db.QueryRowContext(ctx, `SELECT valeur FROM generations WHERE nom = ?`, nom).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return v, err
}

// Incrementer augmente le compteur (dans la transaction de la modification).
func Incrementer(ctx context.Context, x execer, nom string) error {
	_, err := x.ExecContext(ctx, `INSERT INTO generations(nom, valeur) VALUES (?, 1)
		ON CONFLICT(nom) DO UPDATE SET valeur = valeur + 1`, nom)
	return err
}

func audit(ctx context.Context, x execer, le int64, qui, action, objet, avant, apres string) error {
	_, err := x.ExecContext(ctx, `INSERT INTO audit(le, qui, action, objet, avant, apres) VALUES (?, ?, ?, ?, ?, ?)`,
		le, qui, action, objet, avant, apres)
	return err
}

// ListerRegles renvoie toutes les règles (actives ou non), triées par groupe
// puis nom. Une définition abîmée en base est une erreur (jamais ignorée en
// silence).
func ListerRegles(ctx context.Context, db *sql.DB) ([]Regle, error) {
	rows, err := db.QueryContext(ctx, `SELECT nom, definition FROM regles`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Regle
	for rows.Next() {
		var nom, def string
		if err := rows.Scan(&nom, &def); err != nil {
			return nil, err
		}
		r, err := definitionGardee(def)
		if err != nil {
			return nil, fmt.Errorf("règle %s abîmée en base : %w", nom, err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Groupe != out[j].Groupe {
			return out[i].Groupe < out[j].Groupe
		}
		return out[i].Nom < out[j].Nom
	})
	return out, nil
}

// definitions : règles déjà décodées, par texte de définition (SPEC § 451).
// Les pages d'alertes relisent la liste plusieurs fois par affichage ;
// décoder les ~180 textes JSON coûtait l'essentiel. La clé est le texte
// lui-même : une règle modifiée a un autre texte, rien ne peut être périmé.
var definitions = struct {
	sync.Mutex
	par map[string]Regle
}{par: map[string]Regle{}}

// definitionsMax : au-delà, on repart de zéro (anciennes versions des règles
// modifiées). ~1 Kio par règle : 1 Mio au plus en pratique.
const definitionsMax = 1024

// definitionGardee : comme lireDefinition, sans décoder deux fois le même
// texte. La copie rendue est à l'appelant : ses étiquettes ne sont pas
// partagées.
func definitionGardee(def string) (Regle, error) {
	definitions.Lock()
	r, ok := definitions.par[def]
	definitions.Unlock()
	if !ok {
		var err error
		if r, err = lireDefinition(def); err != nil {
			return r, err
		}
		definitions.Lock()
		if len(definitions.par) >= definitionsMax {
			clear(definitions.par)
		}
		definitions.par[def] = r
		definitions.Unlock()
	}
	r.Etiquettes = maps.Clone(r.Etiquettes)
	return r, nil
}

func lireDefinition(def string) (Regle, error) {
	var r Regle
	dec := json.NewDecoder(strings.NewReader(def))
	dec.DisallowUnknownFields()
	err := dec.Decode(&r)
	return r, err
}

// Enregistrer ajoute ou remplace des règles (vérifiées d'abord, toutes ou
// aucune), avec une ligne d'audit par règle changée. Renvoie le nombre de
// règles réellement changées.
func Enregistrer(ctx context.Context, db *sql.DB, regles []Regle, qui string, maintenant time.Time) (int, error) {
	vus := map[string]bool{}
	for i := range regles {
		regles[i].Defauts()
		if _, err := regles[i].Valider(); err != nil {
			return 0, err
		}
		if vus[regles[i].Nom] {
			return 0, fmt.Errorf("règle %s en double", regles[i].Nom)
		}
		vus[regles[i].Nom] = true
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	n := 0
	for _, r := range regles {
		def, err := json.Marshal(r)
		if err != nil {
			return 0, err
		}
		var avant string
		err = tx.QueryRowContext(ctx, `SELECT definition FROM regles WHERE nom = ?`, r.Nom).Scan(&avant)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return 0, err
		}
		if avant == string(def) {
			continue
		}
		// Règle d'un modèle (SPEC § 27) : seul le modèle la change (même
		// origine) ; un import ou une autre source ne l'écrase pas.
		if avant != "" {
			if ancienne, err := lireDefinition(avant); err == nil && strings.HasPrefix(ancienne.Origine, "modele:") && ancienne.Origine != r.Origine {
				return 0, fmt.Errorf("règle %s : gérée par le %s, à changer dans le modèle", r.Nom, strings.Replace(ancienne.Origine, "modele:", "modèle ", 1))
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO regles(nom, definition, modifie_le, modifie_par) VALUES (?, ?, ?, ?)
			ON CONFLICT(nom) DO UPDATE SET definition = excluded.definition, modifie_le = excluded.modifie_le,
			modifie_par = excluded.modifie_par`, r.Nom, string(def), maintenant.Unix(), qui); err != nil {
			return 0, err
		}
		if err := audit(ctx, tx, maintenant.Unix(), qui, "regle", r.Nom, avant, string(def)); err != nil {
			return 0, err
		}
		n++
	}
	if n > 0 {
		if err := Incrementer(ctx, tx, "regles"); err != nil {
			return 0, err
		}
	}
	return n, tx.Commit()
}

// Supprimer retire une règle (ses alertes en cours sont résolues au
// rechargement).
func Supprimer(ctx context.Context, db *sql.DB, nom, qui string, maintenant time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	var avant string
	if err := tx.QueryRowContext(ctx, `SELECT definition FROM regles WHERE nom = ?`, nom).Scan(&avant); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("règle %s inconnue", nom)
		}
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM regles WHERE nom = ?`, nom); err != nil {
		return err
	}
	if err := audit(ctx, tx, maintenant.Unix(), qui, "regle_supprimee", nom, avant, ""); err != nil {
		return err
	}
	if err := Incrementer(ctx, tx, "regles"); err != nil {
		return err
	}
	return tx.Commit()
}

// Activer active ou désactive une règle.
func Activer(ctx context.Context, db *sql.DB, nom string, active bool, qui string, maintenant time.Time) error {
	rs, err := ListerRegles(ctx, db)
	if err != nil {
		return err
	}
	for _, r := range rs {
		if r.Nom == nom {
			r.Active = active
			_, err := Enregistrer(ctx, db, []Regle{r}, qui, maintenant)
			return err
		}
	}
	return fmt.Errorf("règle %s inconnue", nom)
}

// Historique : dernières alertes (en cours et résolues), plus récentes d'abord.
func Historique(ctx context.Context, db *sql.DB, limite int) ([]Alerte, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, regle, etiquettes, gravite, etat, debut, active_le, fin,
		valeur_debut, valeur_max, valeur, resume, acquittee_le, acquittee_par, commentaire
		FROM alertes ORDER BY id DESC LIMIT ?`, limite)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Alerte
	for rows.Next() {
		var a Alerte
		var etq string
		var debut, activeLe, fin, ackLe int64
		if err := rows.Scan(&a.ID, &a.Regle, &etq, &a.Gravite, &a.Etat, &debut, &activeLe, &fin,
			&a.ValeurDebut, &a.ValeurMax, &a.Valeur, &a.Resume, &ackLe, &a.AcquitteePar, &a.Commentaire); err != nil {
			return nil, err
		}
		a.Etiquettes = etiquettesJSON(etq)
		a.Debut, a.ActiveLe, a.Fin, a.AcquitteeLe = depuisMs(debut), depuisMs(activeLe), depuisMs(fin), depuisMs(ackLe)
		out = append(out, a)
	}
	return out, rows.Err()
}

// PurgerHistorique efface les alertes résolues avant la date donnée.
func PurgerHistorique(ctx context.Context, db *sql.DB, avant time.Time) (int64, error) {
	res, err := db.ExecContext(ctx, `DELETE FROM alertes WHERE etat = 'resolue' AND fin < ?`, avant.UnixMilli())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// etiquettesJSON lit des étiquettes gardées en JSON (vide si illisible).
func etiquettesJSON(s string) labels.Labels {
	var mp map[string]string
	if err := json.Unmarshal([]byte(s), &mp); err != nil {
		return labels.EmptyLabels()
	}
	return labels.FromMap(mp)
}

// Filtre de l'historique (interface) : pagination par numéro décroissant.
type Filtre struct {
	Avant int64 // numéros plus petits que celui-ci (0 = depuis le plus récent)
	// Apres : numéros plus grands que celui-ci, les Limite plus proches
	// (lien « Plus récentes », SPEC § 182) ; rendus du plus récent au plus
	// ancien, comme les autres. Ignoré si Avant est donné.
	Apres   int64
	Regle   string // nom exact
	Machine string // étiquette instance exacte
	Gravite string
	Limite  int // 200 au plus
	// Étiquette exacte (fiches, SPEC § 68) : sonde, service (application),
	// name (conteneur). Clés fixes : jamais tirées de la requête.
	Sonde, Application, Conteneur string
	// Activees : seulement les alertes passées en alerte (pas les
	// conditions restées en attente), pour « Dernières alertes » (§ 72).
	Activees bool
	// Machines : si non nil, seulement les alertes de ces machines (compte
	// limité à un site ou à un groupe, SPEC § 176). Liste vide = aucune.
	Machines []string
	// Coupures : nom → date (ms) ; alertes commencées avant laissées de côté
	// (machine supprimée dont le nom a resservi, SPEC § 316).
	Coupures map[string]int64
	// Depuis : en alerte à un moment depuis cette date, même commencée avant
	// (chiffre « 7 jours » de la page Règles, SPEC § 564) ; zéro : toutes.
	Depuis time.Time
	// Jusqua : passées en alerte avant cette date ; zéro : toutes.
	Jusqua time.Time
}

// ExprMachine : la machine d'une alerte en SQL, même règle que Alerte.Machine().
// Index alertes_machine (migration 0094) : ne pas changer l'une sans l'autre.
const ExprMachine = `COALESCE(NULLIF(json_extract(etiquettes, '$.instance'), ''), NULLIF(json_extract(etiquettes, '$.host'), ''), json_extract(etiquettes, '$.src_ip'))`

// HistoriqueFiltre : alertes (toutes, en cours comprises), plus récentes d'abord.
func HistoriqueFiltre(ctx context.Context, db *sql.DB, f Filtre) ([]Alerte, error) {
	if f.Machines != nil && len(f.Machines) == 0 {
		return nil, nil
	}
	q, args := requeteFiltre(f)
	as, err := lireAlertes(ctx, db, q, args...)
	if f.Apres > 0 && f.Avant <= 0 { // remises du plus récent au plus ancien
		slices.Reverse(as)
	}
	return as, err
}

// requeteFiltre : la requête de HistoriqueFiltre et ses valeurs.
func requeteFiltre(f Filtre) (string, []any) {
	if f.Limite <= 0 || f.Limite > 200 {
		f.Limite = 200
	}
	q := `SELECT id, regle, etiquettes, gravite, etat, debut, active_le, fin, valeur_debut, valeur_max, valeur, resume,
		acquittee_le, acquittee_par, commentaire, description, acquittee_jusqua FROM alertes WHERE 1 = 1`
	var args []any
	apres := f.Apres > 0 && f.Avant <= 0
	if f.Avant > 0 {
		q += ` AND id < ?`
		args = append(args, f.Avant)
	}
	if apres {
		q += ` AND id > ?`
		args = append(args, f.Apres)
	}
	if f.Regle != "" {
		q += ` AND regle = ?`
		args = append(args, f.Regle)
	}
	if f.Machine != "" {
		// Même règle que Alerte.Machine() : instance, sinon host, sinon
		// src_ip (relecture du 21/11 : une alerte qui ne portait que « host »
		// apparaissait sur la fiche mais pas dans la liste filtrée).
		// NULLIF : une étiquette vide compte comme absente (comme Machine()).
		q += ` AND ` + ExprMachine + ` = ?`
		args = append(args, f.Machine)
	}
	if f.Machines != nil {
		q += ` AND ` + ExprMachine + ` IN (?` + strings.Repeat(`, ?`, len(f.Machines)-1) + `)`
		for _, m := range f.Machines {
			args = append(args, m)
		}
	}
	for _, m := range f.Machines { // seulement les noms cherchés : liste courte
		if le := f.Coupures[m]; le > 0 {
			q += ` AND NOT (` + ExprMachine + ` = ? AND debut < ?)`
			args = append(args, m, le)
		}
	}
	if le := f.Coupures[f.Machine]; f.Machine != "" && le > 0 {
		q += ` AND debut >= ?`
		args = append(args, le)
	}
	if f.Activees {
		q += ` AND active_le > 0`
	}
	if !f.Depuis.IsZero() {
		q += ` AND active_le > 0 AND (etat != 'resolue' OR fin > ?)`
		args = append(args, f.Depuis.UnixMilli())
	}
	if !f.Jusqua.IsZero() {
		q += ` AND active_le > 0 AND active_le < ?`
		args = append(args, f.Jusqua.UnixMilli())
	}
	if f.Gravite != "" {
		q += ` AND gravite = ?`
		args = append(args, f.Gravite)
	}
	for _, x := range []struct{ cle, val string }{{"sonde", f.Sonde}, {"service", f.Application}, {"name", f.Conteneur}} {
		if x.val != "" {
			q += ` AND json_extract(etiquettes, '$.` + x.cle + `') = ?`
			args = append(args, x.val)
		}
	}
	if apres {
		return q + ` ORDER BY id ASC LIMIT ?`, append(args, f.Limite) // les plus proches de Apres
	}
	return q + ` ORDER BY id DESC LIMIT ?`, append(args, f.Limite)
}

// HistoriquePeriode : alertes passées en alerte qui chevauchent la période
// (en cours comprises), dans l'ordre de leur passage en alerte ; limite au
// plus (frise de la page Alertes, SPEC § 28).
func HistoriquePeriode(ctx context.Context, db *sql.DB, debut, fin time.Time, limite int) ([]Alerte, error) {
	// Les plus récentes au-delà de la limite, remises dans l'ordre (relecture
	// du 21/11 : la limite gardait les plus anciennes, et les alertes en
	// cours manquaient quand il y en avait beaucoup).
	q := `SELECT * FROM (SELECT id, regle, etiquettes, gravite, etat, debut, active_le, fin, valeur_debut, valeur_max, valeur, resume,
		acquittee_le, acquittee_par, commentaire, description, acquittee_jusqua FROM alertes
		WHERE active_le > 0 AND active_le < ? AND (fin = 0 OR fin > ?) ORDER BY active_le DESC LIMIT ?) ORDER BY active_le`
	return lireAlertes(ctx, db, q, fin.UnixMilli(), debut.UnixMilli(), limite)
}

// InfosPeriode : comme HistoriquePeriode, seulement les alertes « info »
// (condensé du jour). La limite ne compte que les infos (revue du 16/12,
// SPEC § 230.3 : un jour chargé en avertissements les faisait sortir).
func InfosPeriode(ctx context.Context, db *sql.DB, debut, fin time.Time, limite int) ([]Alerte, error) {
	q := `SELECT * FROM (SELECT id, regle, etiquettes, gravite, etat, debut, active_le, fin, valeur_debut, valeur_max, valeur, resume,
		acquittee_le, acquittee_par, commentaire, description, acquittee_jusqua FROM alertes
		WHERE gravite = ? AND active_le > 0 AND active_le < ? AND (fin = 0 OR fin > ?) ORDER BY active_le DESC LIMIT ?) ORDER BY active_le`
	return lireAlertes(ctx, db, q, Info, fin.UnixMilli(), debut.UnixMilli(), limite)
}

func lireAlertes(ctx context.Context, db *sql.DB, q string, args ...any) ([]Alerte, error) {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Alerte
	for rows.Next() {
		var a Alerte
		var etq string
		var debut, activeLe, fin, ackLe, ackJusqua int64
		if err := rows.Scan(&a.ID, &a.Regle, &etq, &a.Gravite, &a.Etat, &debut, &activeLe, &fin,
			&a.ValeurDebut, &a.ValeurMax, &a.Valeur, &a.Resume, &ackLe, &a.AcquitteePar, &a.Commentaire, &a.Description, &ackJusqua); err != nil {
			return nil, err
		}
		a.Etiquettes = etiquettesJSON(etq)
		a.Debut, a.ActiveLe, a.Fin, a.AcquitteeLe = depuisMs(debut), depuisMs(activeLe), depuisMs(fin), depuisMs(ackLe)
		a.AcquitteeJusqua = depuisMs(ackJusqua)
		out = append(out, a)
	}
	return out, rows.Err()
}

// ATraiter : alertes actives pas prises en charge (numéro et étiquettes
// seulement), par l'index des alertes en cours : pastille du téléphone.
func ATraiter(ctx context.Context, db *sql.DB) ([]Alerte, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, etiquettes FROM alertes WHERE etat != 'resolue' AND etat = 'active' AND acquittee_le = 0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Alerte
	for rows.Next() {
		var a Alerte
		var etq string
		if err := rows.Scan(&a.ID, &etq); err != nil {
			return nil, err
		}
		a.Etiquettes = etiquettesJSON(etq)
		out = append(out, a)
	}
	return out, rows.Err()
}

// LireAlerte : une alerte par son numéro.
func LireAlerte(ctx context.Context, db *sql.DB, id int64) (Alerte, error) {
	q := Filtre{Avant: id + 1, Limite: 1}
	as, err := HistoriqueFiltre(ctx, db, q)
	if err != nil {
		return Alerte{}, err
	}
	if len(as) == 0 || as[0].ID != id {
		return Alerte{}, fmt.Errorf("alerte %d inconnue", id)
	}
	return as[0], nil
}

// CompterRecentes : passages en alerte de la règle sur la machine depuis
// « depuis », sauf l'alerte « sauf » (SPEC § 224.15). Lit par l'index
// alertes_active_le : coût borné par les alertes de la période.
func CompterRecentes(ctx context.Context, db *sql.DB, regle, machine string, depuis time.Time, sauf int64) (int, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM alertes WHERE active_le > ? AND regle = ? AND id != ? AND `+ExprMachine+` = ?`,
		depuis.UnixMilli(), regle, sauf, machine).Scan(&n)
	return n, err
}

// CompterParRegle : alertes de chaque règle en cours à un moment depuis
// « depuis » (SPEC § 564 : quelles règles sonnent souvent), celles
// commencées avant et encore ouvertes comprises. Deux lectures par index
// (alertes_en_cours, alertes_fin) : coût borné par les alertes de la période.
// « +active_le » : sans le +, SQLite prend l'index sur active_le et relit
// tout l'historique.
func CompterParRegle(ctx context.Context, db *sql.DB, depuis time.Time) (map[string]int, error) {
	rows, err := db.QueryContext(ctx, `SELECT regle, COUNT(*) FROM (
		SELECT regle FROM alertes WHERE etat != 'resolue' AND +active_le > 0
		UNION ALL SELECT regle FROM alertes WHERE etat = 'resolue' AND fin > ? AND +active_le > 0) GROUP BY regle`, depuis.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var regle string
		var n int
		if err := rows.Scan(&regle, &n); err != nil {
			return nil, err
		}
		out[regle] = n
	}
	return out, rows.Err()
}
