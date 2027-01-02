// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// Réglages lus avant d'être modifiés (revue du 02/01). Plusieurs réglages sont
// gardés dans un seul document : changer une ligne, c'est relire tout, puis
// tout réécrire. Une lecture ratée ne doit donc jamais passer pour « rien de
// réglé » : le reste serait effacé. Comme lireBlocageSur : rien n'est écrit, et
// l'erreur est montrée.

// errReglage : lecture ratée ou document illisible, avant une écriture.
func errReglage(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("réglage illisible, rien n'est changé : %w", err)
}

// lecteurLigne : *sql.DB ou *sql.Tx.
type lecteurLigne interface {
	QueryRowContext(ctx context.Context, requete string, args ...any) *sql.Row
}

// lireReglageSur : le document de cette clé dans v ; v ne change pas s'il n'y a
// rien d'enregistré. Dans une transaction, deux enregistrements en même temps
// ne s'effacent pas l'un l'autre.
func lireReglageSur(ctx context.Context, x lecteurLigne, cle string, v any) error {
	var s string
	switch err := x.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cle).Scan(&s); {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return errReglage(err)
	}
	return errReglage(json.Unmarshal([]byte(s), v))
}
