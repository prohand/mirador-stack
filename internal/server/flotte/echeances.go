// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// Garantie et fin de support d'une machine (SPEC § 280), saisies à la main.

// GarantieNoteMax : longueur de la note (vendeur, numéro de contrat…).
const GarantieNoteMax = 200

// Echeances : dates « AAAA-MM-JJ », vides si inconnues. Support vide : la
// console cherche la date d'après le système de la machine.
type Echeances struct {
	Garantie, GarantieNote, Support string
}

func (e *Echeances) valider() error {
	for _, d := range []*string{&e.Garantie, &e.Support} {
		if *d = strings.TrimSpace(*d); *d == "" {
			continue
		}
		t, err := time.Parse(time.DateOnly, *d)
		if err != nil {
			return errors.New("date invalide (AAAA-MM-JJ)")
		}
		if t.Year() < 1990 || t.Year() > 2100 {
			return errors.New("date hors limites (1990 à 2100)")
		}
	}
	e.GarantieNote = strings.Join(strings.Fields(e.GarantieNote), " ") // une seule ligne
	if !utf8.ValidString(e.GarantieNote) || utf8.RuneCountInString(e.GarantieNote) > GarantieNoteMax {
		return errors.New("note de garantie : 200 caractères au plus")
	}
	return nil
}

// DefinirEcheances remplace les dates de la machine. L'audit garde les
// dates, pas la note (elle peut porter un numéro de contrat).
func DefinirEcheances(ctx context.Context, db *sql.DB, nom string, e Echeances, qui string, maintenant time.Time) error {
	if err := e.valider(); err != nil {
		return err
	}
	ouAucune := func(s string) string {
		if s == "" {
			return "aucune"
		}
		return s
	}
	apres := "garantie " + ouAucune(e.Garantie) + ", support " + ouAucune(e.Support)
	return changer(ctx, db, nom, qui, "machine_echeances", apres, maintenant, func(tx *sql.Tx, id int64) error {
		_, err := tx.ExecContext(ctx, `UPDATE machines SET garantie_fin = ?, garantie_note = ?, support_fin = ? WHERE id = ?`,
			e.Garantie, e.GarantieNote, e.Support, id)
		return err
	})
}

// ToutesEcheances : dates saisies, par nom ; seulement les machines qui en ont.
func ToutesEcheances(ctx context.Context, db *sql.DB) (map[string]Echeances, error) {
	rows, err := db.QueryContext(ctx, `SELECT nom, garantie_fin, garantie_note, support_fin FROM machines
		WHERE garantie_fin <> '' OR garantie_note <> '' OR support_fin <> ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Echeances{}
	for rows.Next() {
		var nom string
		var e Echeances
		if err := rows.Scan(&nom, &e.Garantie, &e.GarantieNote, &e.Support); err != nil {
			return out, err
		}
		out[nom] = e
	}
	return out, rows.Err()
}
