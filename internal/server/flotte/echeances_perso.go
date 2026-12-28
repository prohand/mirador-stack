// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Échéances écrites à la main (SPEC § 500) : contrats, licences,
// abonnements… que mirador ne peut pas trouver tout seul.

const (
	EcheancePersoNomMax  = 100 // caractères
	EcheancePersoNoteMax = 300
	echeancesPersoMax    = 500
	// gardeEcheancePasse : l'alerte s'arrête ce nombre de jours après la date
	// (la page, elle, la montre toujours).
	gardeEcheancePasse = 7

	// MetriqueEcheance : jours restants, écrite par le serveur dès le jour du
	// rappel (règle EcheanceProche).
	MetriqueEcheance = "mirador_echeance_proche_jours"
)

// GenresEcheancePerso : dans l'ordre du choix.
var GenresEcheancePerso = []string{"contrat", "licence", "abonnement", "autre"}

// RappelsEcheancePerso : jours avant la date ; -1 : pas d'alerte.
var RappelsEcheancePerso = []int{7, 14, 30, 60, 90, -1}

// EcheancePerso : une échéance.
type EcheancePerso struct {
	ID         int64
	Nom, Genre string
	Date       string // AAAA-MM-JJ
	Rappel     int
	Note       string
	Auto       bool
}

// Jour : la date ; faux : illisible.
func (e EcheancePerso) Jour() (time.Time, bool) {
	d, err := time.Parse(time.DateOnly, e.Date)
	return d, err == nil
}

// ARappeler : jours restants, si le rappel est arrivé. aujourdhui : jour dans
// le fuseau de l'interface, à minuit UTC comme Jour.
func (e EcheancePerso) ARappeler(aujourdhui time.Time) (int, bool) {
	d, ok := e.Jour()
	if !ok || e.Rappel < 0 {
		return 0, false
	}
	reste := int(d.Sub(aujourdhui) / (24 * time.Hour))
	return reste, reste <= e.Rappel && reste >= -gardeEcheancePasse
}

func texteCourt(s, quoi string, max int) (string, error) {
	s = strings.Join(strings.Fields(strings.ToValidUTF8(s, "")), " ")
	if n := utf8.RuneCountInString(s); n > max {
		return "", fmt.Errorf("%s trop long : %d caractères, %d au plus", quoi, n, max)
	}
	if strings.ContainsFunc(s, unicode.IsControl) {
		return "", fmt.Errorf("%s : caractère de contrôle refusé", quoi)
	}
	return s, nil
}

func (e *EcheancePerso) valider(maintenant time.Time) error {
	var err error
	if e.Nom, err = texteCourt(e.Nom, "nom", EcheancePersoNomMax); err != nil {
		return err
	}
	if e.Note, err = texteCourt(e.Note, "note", EcheancePersoNoteMax); err != nil {
		return err
	}
	d, ok := e.Jour()
	switch {
	case e.Nom == "":
		return errors.New("échéance : donner un nom")
	case !slices.Contains(GenresEcheancePerso, e.Genre):
		return errors.New("échéance : genre inconnu")
	case !slices.Contains(RappelsEcheancePerso, e.Rappel):
		return errors.New("échéance : rappel inconnu")
	case !ok:
		return errors.New("échéance : date illisible")
	case d.Before(maintenant.AddDate(-1, 0, 0)) || d.After(maintenant.AddDate(50, 0, 0)):
		return errors.New("échéance : date trop loin dans le passé ou l'avenir")
	}
	return nil
}

// EcrireEcheancePerso ajoute (ID à 0) ou remplace une échéance.
func EcrireEcheancePerso(ctx context.Context, db *sql.DB, e EcheancePerso, qui string, maintenant time.Time) error {
	if err := e.valider(maintenant); err != nil {
		return err
	}
	return changerEcheance(ctx, db, "echeance_perso", e.Nom, e.Date, qui, maintenant, func(tx *sql.Tx) (sql.Result, error) {
		if e.ID != 0 {
			return tx.ExecContext(ctx, `UPDATE echeances_perso SET nom = ?, genre = ?, date = ?, rappel = ?, note = ?, auto = ?, ecrit_le = ?, qui = ? WHERE id = ?`,
				e.Nom, e.Genre, e.Date, e.Rappel, e.Note, e.Auto, maintenant.Unix(), qui, e.ID)
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM echeances_perso`).Scan(&n); err != nil {
			return nil, err
		}
		if n >= echeancesPersoMax {
			return nil, fmt.Errorf("trop d'échéances : %d au plus", echeancesPersoMax)
		}
		return tx.ExecContext(ctx, `INSERT INTO echeances_perso(nom, genre, date, rappel, note, auto, ecrit_le, qui) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			e.Nom, e.Genre, e.Date, e.Rappel, e.Note, e.Auto, maintenant.Unix(), qui)
	})
}

// RetirerEcheancePerso : supprime une échéance.
func RetirerEcheancePerso(ctx context.Context, db *sql.DB, id int64, qui string, maintenant time.Time) error {
	e, err := LireEcheancePerso(ctx, db, id)
	if err != nil {
		return err
	}
	return changerEcheance(ctx, db, "echeance_perso_retiree", e.Nom, "", qui, maintenant, func(tx *sql.Tx) (sql.Result, error) {
		return tx.ExecContext(ctx, `DELETE FROM echeances_perso WHERE id = ?`, id)
	})
}

var errEcheanceInconnue = errors.New("échéance introuvable")

func changerEcheance(ctx context.Context, db *sql.DB, action, nom, apres, qui string, t time.Time, f func(*sql.Tx) (sql.Result, error)) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	r, err := f(tx)
	if err != nil {
		return err
	}
	if n, err := r.RowsAffected(); err != nil || n == 0 {
		return errors.Join(err, errEcheanceInconnue)
	}
	// La note n'est pas copiée dans l'audit : elle peut porter un numéro de client.
	if _, err := tx.ExecContext(ctx, `INSERT INTO audit(le, qui, action, objet, apres) VALUES (?, ?, ?, ?, ?)`, t.Unix(), qui, action, nom, apres); err != nil {
		return err
	}
	return tx.Commit()
}

// LireEcheancePerso : une échéance.
func LireEcheancePerso(ctx context.Context, db *sql.DB, id int64) (EcheancePerso, error) {
	es, err := echeancesPerso(ctx, db, id)
	if err == nil && (id == 0 || len(es) == 0) {
		err = errEcheanceInconnue
	}
	if err != nil {
		return EcheancePerso{}, err
	}
	return es[0], nil
}

// EcheancesPerso : toutes, par date.
func EcheancesPerso(ctx context.Context, db *sql.DB) ([]EcheancePerso, error) {
	return echeancesPerso(ctx, db, 0)
}

// echeancesPerso : une seule échéance, ou toutes (0).
func echeancesPerso(ctx context.Context, db *sql.DB, id int64) ([]EcheancePerso, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, nom, genre, date, rappel, note, auto FROM echeances_perso WHERE ? = 0 OR id = ? ORDER BY date, id`, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EcheancePerso
	for rows.Next() {
		var e EcheancePerso
		if err := rows.Scan(&e.ID, &e.Nom, &e.Genre, &e.Date, &e.Rappel, &e.Note, &e.Auto); err != nil {
			return out, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// EtapesReprise : étapes choisies pour rallumer (SPEC § 502), par machine.
func EtapesReprise(ctx context.Context, db *sql.DB) (map[string]int, error) {
	rows, err := db.QueryContext(ctx, `SELECT nom, reprise_etape FROM machines WHERE reprise_etape > 0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var nom string
		var n int
		if err := rows.Scan(&nom, &n); err != nil {
			return out, err
		}
		out[nom] = n
	}
	return out, rows.Err()
}

// ChoisirEtapeReprise : 0 = d'après ce que mirador sait.
func ChoisirEtapeReprise(ctx context.Context, db *sql.DB, nom string, etape int, qui string, maintenant time.Time) error {
	return changer(ctx, db, nom, qui, "machine_reprise", fmt.Sprint(etape), maintenant, func(tx *sql.Tx, id int64) error {
		_, err := tx.ExecContext(ctx, `UPDATE machines SET reprise_etape = ? WHERE id = ?`, etape, id)
		return err
	})
}
