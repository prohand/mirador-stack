// SPDX-License-Identifier: GPL-3.0-or-later

package changements

// « C'est moi » sur l'alerte d'un compte, de droits, d'un fichier ou d'une
// tâche (SPEC § 606) : le changement est reconnu, son alerte n'est plus tenue
// 24 h. La marque est sur la ligne du changement : elle suit la machine
// (renommée, supprimée) et part avec elle au bout de 90 jours. Le même
// changement fait plus tard est une nouvelle ligne : il alerte de nouveau.

import (
	"context"
	"database/sql"
	"time"
)

// DureeAlerte : une alerte de changement est tenue ce temps-là.
const DureeAlerte = 24 * time.Hour

// Cle : ce qui distingue deux alertes de changement.
type Cle struct{ Machine, Type, Detail string }

// AAlerter : comme ListerType, sans les changements reconnus.
func AAlerter(ctx context.Context, db *sql.DB, typ string, t time.Time, max int) ([]Changement, error) {
	return lister(ctx, db, Choix{Type: typ, Depuis: t.Add(-DureeAlerte), Max: max, sansReconnus: true})
}

// DerniersAAlerter : heure du dernier changement pas reconnu, pour chaque
// alerte possible à cette heure. Sert à dire quand l'alerte se fermera.
func DerniersAAlerter(ctx context.Context, db *sql.DB, t time.Time) (map[Cle]time.Time, error) {
	rows, err := db.QueryContext(ctx, `SELECT machine, type, detail, max(le) FROM changements
		WHERE le >= ? AND type IN (?, ?, ?, ?, ?) AND reconnu = '' GROUP BY machine, type, detail`,
		t.Add(-DureeAlerte).Unix(), Compte, Droits, Fichier, Tache, Suid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[Cle]time.Time{}
	for rows.Next() {
		var k Cle
		var le int64
		if err := rows.Scan(&k.Machine, &k.Type, &k.Detail, &le); err != nil {
			return nil, err
		}
		out[k] = time.Unix(le, 0)
	}
	return out, rows.Err()
}

// DernierID : numéro du dernier changement noté, gardé dans la page. Un
// changement arrivé après l'affichage n'a pas été vu : il n'est pas reconnu.
func DernierID(ctx context.Context, db *sql.DB) (id int64, err error) {
	err = db.QueryRowContext(ctx, `SELECT coalesce(max(id), 0) FROM changements`).Scan(&id)
	return id, err
}

// Reconnaitre : ce changement est voulu, d'après qui. jusqua : DernierID de la
// page affichée.
func Reconnaitre(ctx context.Context, tx *sql.Tx, k Cle, jusqua int64, qui string) error {
	_, err := tx.ExecContext(ctx, `UPDATE changements SET reconnu = ?
		WHERE machine = ? AND type = ? AND detail = ? AND id <= ? AND reconnu = ''`, qui, k.Machine, k.Type, k.Detail, jusqua)
	return err
}
