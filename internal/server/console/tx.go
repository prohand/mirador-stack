// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"database/sql"
)

// dansTx : f dans une transaction, validée si f réussit, annulée sinon
// (revue du 16/12, SPEC § 230.4 : le même enchaînement BeginTx / Rollback
// / Commit était recopié dans chaque page).
func (c *Console) dansTx(ctx context.Context, f func(tx *sql.Tx) error) error {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := f(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}
