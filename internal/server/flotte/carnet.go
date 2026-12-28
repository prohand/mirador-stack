// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Carnet d'interventions d'une machine (SPEC § 498) : ce qui a été fait à la
// main (« disque changé »), écrit par un administrateur.

const (
	InterventionMax     = 500  // caractères
	interventionsMax    = 2000 // par machine
	interventionAvenir  = 10 * time.Minute
	interventionPassees = 20 // années
)

// Intervention : une ligne du carnet.
type Intervention struct {
	ID         int64
	Machine    string
	Le         time.Time
	Texte, Qui string
	Apres      bool // écrite plus d'un jour après
}

// NoterIntervention ajoute une ligne. L'audit ne garde que la longueur,
// comme pour les notes.
func NoterIntervention(ctx context.Context, db *sql.DB, nom, texte string, le time.Time, qui string, maintenant time.Time) error {
	texte = strings.Join(strings.Fields(strings.ToValidUTF8(texte, "")), " ")
	n := utf8.RuneCountInString(texte)
	switch {
	case n == 0:
		return errors.New("intervention : écrire ce qui a été fait")
	case n > InterventionMax:
		return fmt.Errorf("intervention trop longue : %d caractères, %d au plus", n, InterventionMax)
	case strings.ContainsFunc(texte, unicode.IsControl):
		return errors.New("intervention : caractère de contrôle refusé")
	case le.After(maintenant.Add(interventionAvenir)):
		return errors.New("intervention : la date est dans le futur")
	case le.Before(maintenant.AddDate(-interventionPassees, 0, 0)):
		return errors.New("intervention : date trop ancienne")
	}
	return changer(ctx, db, nom, qui, "machine_carnet", fmt.Sprintf("%d caractères", n), maintenant, func(tx *sql.Tx, id int64) error {
		var deja int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM interventions WHERE machine_id = ?`, id).Scan(&deja); err != nil {
			return err
		}
		if deja >= interventionsMax {
			return fmt.Errorf("carnet plein : %d lignes, retirer les plus anciennes", interventionsMax)
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO interventions(machine_id, le, texte, qui, ecrit_le) VALUES (?, ?, ?, ?, ?)`,
			id, le.Unix(), texte, qui, maintenant.Unix())
		return err
	})
}

// RetirerIntervention : une ligne de cette machine seulement.
func RetirerIntervention(ctx context.Context, db *sql.DB, nom string, ligne int64, qui string, maintenant time.Time) error {
	return changer(ctx, db, nom, qui, "machine_carnet_retire", "", maintenant, func(tx *sql.Tx, id int64) error {
		r, err := tx.ExecContext(ctx, `DELETE FROM interventions WHERE id = ? AND machine_id = ?`, ligne, id)
		if err != nil {
			return err
		}
		if n, err := r.RowsAffected(); err != nil || n == 0 {
			return errors.Join(err, errors.New("ligne du carnet introuvable"))
		}
		return nil
	})
}

// Interventions entre deux dates, les plus récentes d'abord ; nom vide :
// toutes les machines.
func Interventions(ctx context.Context, db *sql.DB, nom string, debut, fin time.Time, max int) ([]Intervention, error) {
	rows, err := db.QueryContext(ctx, `SELECT i.id, m.nom, i.le, i.texte, i.qui, i.ecrit_le FROM interventions i JOIN machines m ON m.id = i.machine_id
		WHERE i.le BETWEEN ?1 AND ?2 AND (?3 = '' OR m.nom = ?3) ORDER BY i.le DESC, i.id DESC LIMIT ?4`, debut.Unix(), fin.Unix(), nom, max)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Intervention
	for rows.Next() {
		var i Intervention
		var le, ecrit int64
		if err := rows.Scan(&i.ID, &i.Machine, &le, &i.Texte, &i.Qui, &ecrit); err != nil {
			return out, err
		}
		i.Le, i.Apres = time.Unix(le, 0), ecrit-le > 86400
		out = append(out, i)
	}
	return out, rows.Err()
}
