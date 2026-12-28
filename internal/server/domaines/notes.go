// SPDX-License-Identifier: GPL-3.0-or-later

package domaines

import (
	"context"
	"database/sql"
	"errors"
	"time"
	"unicode/utf8"
)

// Note : ce que l'administrateur écrit sur un domaine (SPEC § 470).
type Note struct {
	Nom            string
	Prix           int64  // centimes par an ; 0 : pas écrit
	Renouvellement string // RenouvelleAuto, RenouvelleMain ; vide : pas écrit
	Responsable    string
	Note           string
	Expire         string // « 2027-05-31 », quand le registre ne la donne pas (SPEC § 472)
	Par            string
	Le             int64
}

const (
	RenouvelleAuto = "auto"
	RenouvelleMain = "manuel"

	maxPrix = 100_000_00 // centimes
)

// Vide : rien d'écrit.
func (n Note) Vide() bool {
	return n.Prix == 0 && n.Renouvellement == "" && n.Responsable == "" && n.Note == "" && n.Expire == ""
}

// Valider : bornes d'une note.
func (n Note) Valider() error {
	switch {
	case n.Prix < 0 || n.Prix > maxPrix:
		return errors.New("prix entre 0 et 100 000 par an")
	case n.Renouvellement != "" && n.Renouvellement != RenouvelleAuto && n.Renouvellement != RenouvelleMain:
		return errors.New("renouvellement inconnu")
	case utf8.RuneCountInString(n.Responsable) > 100:
		return errors.New("« Qui s'en occupe » : 100 caractères au plus")
	case utf8.RuneCountInString(n.Note) > 1000:
		return errors.New("note de 1000 caractères au plus")
	case n.Expire != "" && dateSaisie(n.Expire).IsZero():
		return errors.New("date d'expiration : jour, mois et année, entre 2000 et 2100")
	}
	return nil
}

// ExpireLe : « 31/05/2027 » ; vide : pas écrite.
func (n Note) ExpireLe() string {
	if t := dateSaisie(n.Expire); !t.IsZero() {
		return t.Format("02/01/2006")
	}
	return ""
}

// dateSaisie : à midi en temps universel, le même jour dans tous les fuseaux ;
// zéro : pas une date.
func dateSaisie(s string) time.Time {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil || t.Year() < 2000 || t.Year() > 2100 {
		return time.Time{}
	}
	return t.Add(12 * time.Hour)
}

// ListerNotes : par nom de domaine.
func ListerNotes(ctx context.Context, db *sql.DB) (map[string]Note, error) {
	rows, err := db.QueryContext(ctx, `SELECT nom, prix, renouvellement, responsable, note, expire, par, le FROM domaines_notes`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Note{}
	for rows.Next() {
		var n Note
		if err := rows.Scan(&n.Nom, &n.Prix, &n.Renouvellement, &n.Responsable, &n.Note, &n.Expire, &n.Par, &n.Le); err != nil {
			return nil, err
		}
		out[n.Nom] = n
	}
	return out, rows.Err()
}

// EcrireNote : dans la transaction du journal d'audit ; vide : effacée.
func EcrireNote(ctx context.Context, tx *sql.Tx, n Note, t time.Time) error {
	if n.Vide() {
		_, err := tx.ExecContext(ctx, `DELETE FROM domaines_notes WHERE nom = ?`, n.Nom)
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO domaines_notes(nom, prix, renouvellement, responsable, note, expire, par, le) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(nom) DO UPDATE SET prix = excluded.prix, renouvellement = excluded.renouvellement, responsable = excluded.responsable,
			note = excluded.note, expire = excluded.expire, par = excluded.par, le = excluded.le`, n.Nom, n.Prix, n.Renouvellement, n.Responsable, n.Note, n.Expire, n.Par, t.Unix())
	return err
}
