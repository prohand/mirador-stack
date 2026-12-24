// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Jetons d'enrôlement encore utilisables, et leur révocation (revue du
// 09/12, M2) : un jeton de déploiement posé sur un partage GPO peut fuiter ;
// il doit pouvoir être coupé tout de suite, sans attendre son expiration.

// JetonActif : jeton d'enrôlement qui peut encore servir.
type JetonActif struct {
	ID                     int64
	CreePar                string
	CreeLe, ExpireLe       int64
	Nom, Site, Env, Groupe string
	Type                   string
	Max, Prises            int // jeton de déploiement : machines au plus, places prises (Max = 0 : usage unique)
}

// ErrJetonInconnu : pas de jeton actif de cet identifiant.
var ErrJetonInconnu = errors.New("jeton inconnu, déjà utilisé ou expiré")

// ListerJetonsActifs : jetons à usage unique pas encore utilisés et jetons
// de déploiement pas expirés, le plus récent d'abord (200 au plus).
func ListerJetonsActifs(ctx context.Context, db *sql.DB, maintenant time.Time) ([]JetonActif, error) {
	rows, err := db.QueryContext(ctx, `SELECT j.id, j.cree_par, j.cree_le, j.expire_le, j.nom, j.site, j.env, j.groupe, j.type,
		j.utilisations_max, (SELECT COUNT(*) FROM jetons_enrolement f WHERE f.parent_id = j.id)
		FROM jetons_enrolement j
		WHERE j.parent_id = 0 AND j.expire_le > ? AND (j.utilisations_max > 0 OR j.utilise_le = 0)
		ORDER BY j.cree_le DESC, j.id DESC LIMIT 200`, maintenant.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []JetonActif
	for rows.Next() {
		var j JetonActif
		if err := rows.Scan(&j.ID, &j.CreePar, &j.CreeLe, &j.ExpireLe, &j.Nom, &j.Site, &j.Env, &j.Groupe, &j.Type,
			&j.Max, &j.Prises); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// RevoquerJeton : le jeton expire maintenant (plus aucune machine ne peut
// s'en servir, ni télécharger l'agent avec). Les machines déjà en attente
// restent à approuver ou refuser dans la page Machines. Tracé dans l'audit.
func RevoquerJeton(ctx context.Context, db *sql.DB, id int64, qui string, maintenant time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	var max, prises int
	var nom string
	err = tx.QueryRowContext(ctx, `SELECT j.utilisations_max, j.nom, (SELECT COUNT(*) FROM jetons_enrolement f WHERE f.parent_id = j.id)
		FROM jetons_enrolement j WHERE j.id = ? AND j.parent_id = 0 AND j.expire_le > ? AND (j.utilisations_max > 0 OR j.utilise_le = 0)`,
		id, maintenant.Unix()).Scan(&max, &nom, &prises)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrJetonInconnu
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE jetons_enrolement SET expire_le = min(expire_le, ?1) WHERE id = ?2 OR (parent_id = ?2 AND token_remis_le > 0)`, maintenant.Unix(), id); err != nil {
		return err
	}
	detail := fmt.Sprintf("jeton n° %d", id)
	if max > 0 {
		detail += fmt.Sprintf(" (déploiement, %d/%d machines)", prises, max)
	} else if nom != "" {
		detail += " (nom " + nom + ")"
	}
	if err := audit(ctx, tx, maintenant.Unix(), qui, "jeton_revoque", "", "", detail, ""); err != nil {
		return err
	}
	return tx.Commit()
}
