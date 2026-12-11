// SPDX-License-Identifier: GPL-3.0-or-later

package server

import "context"

// machinesApprouvees : noms des machines approuvées (habitudes, SPEC § 190).
func (s *Serveur) machinesApprouvees(ctx context.Context) []string {
	rows, err := s.db.QueryContext(ctx, `SELECT nom FROM machines WHERE statut = 'approuvee' ORDER BY nom`)
	if err != nil {
		return nil
	}
	defer rows.Close() //nolint:errcheck // lecture seule
	var out []string
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			out = append(out, n)
		}
	}
	return out
}
