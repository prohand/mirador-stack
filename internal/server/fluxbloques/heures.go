// SPDX-License-Identifier: GPL-3.0-or-later

package fluxbloques

import (
	"context"
	"time"
)

// HeurePareFeu : paquets d'une adresse bloqués pendant une heure.
type HeurePareFeu struct {
	Heure int64 // s
	Nom   string
	N     int64
}

// ParHeure : blocages d'une adresse, heure par heure (chronologie, SPEC
// § 352), la plus récente d'abord. Même lecture par la clé que ParPareFeu.
func (m *Magasin) ParHeure(ctx context.Context, ip string, debut, fin time.Time, max int) ([]HeurePareFeu, error) {
	if m.opt.DB == nil {
		return nil, nil
	}
	rows, err := m.opt.DB.QueryContext(ctx, `WITH RECURSIVE h(x) AS (VALUES(?) UNION ALL SELECT x + 3600 FROM h WHERE x + 3600 <= ?)
		SELECT x, b, sum(n) FROM h CROSS JOIN heures ON heure = x AND genre = '`+gIP+`' AND a = ? GROUP BY x, b ORDER BY 1 DESC, 2 LIMIT ?`,
		debut.Unix()/3600*3600, fin.Unix(), ip, max)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HeurePareFeu
	for rows.Next() {
		var x HeurePareFeu
		if err := rows.Scan(&x.Heure, &x.Nom, &x.N); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
