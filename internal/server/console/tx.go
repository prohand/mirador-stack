// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"database/sql"
	"errors"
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

// reglageChange : un réglage à écrire, puis son effet une fois écrit (suite peut
// être nil).
type reglageChange struct {
	ecrire func(tx *sql.Tx) error
	suite  func() error
}

// appliquer écrit tous les changements, ou aucun (SPEC § 468), puis lance leur
// effet. Les lectures se font avant : la base n'a qu'une connexion.
func (c *Console) appliquer(ctx context.Context, l ...reglageChange) error {
	if len(l) == 0 {
		return nil
	}
	if err := c.dansTx(ctx, func(tx *sql.Tx) error {
		for _, x := range l {
			if err := x.ecrire(tx); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	var errs []error
	for _, x := range l {
		if x.suite != nil {
			errs = append(errs, x.suite())
		}
	}
	return errors.Join(errs...)
}
