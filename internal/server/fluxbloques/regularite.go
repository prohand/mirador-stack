// SPDX-License-Identifier: GPL-3.0-or-later

package fluxbloques

import (
	"context"
	"time"
)

// Vu : ce qu'un pare-feu a envoyé sur une période.
type Vu struct {
	Jours    int       // jours différents avec au moins un blocage
	Derniere time.Time // début de la dernière heure avec un blocage
	N24h     int       // blocages des dernières 24 h
}

// Vus : régularité de chaque pare-feu sur les 7 jours avant fin (page Santé,
// SPEC § 336). L'heure en cours est écrite toutes les 5 min : le compte peut
// avoir ce retard. Une recherche par heure dans la clé de la table (168 en
// tout) : les lignes des adresses et des ports ne sont pas lues.
func (m *Magasin) Vus(ctx context.Context, fin time.Time) (map[string]Vu, error) {
	out := map[string]Vu{}
	if m.opt.DB == nil {
		return out, nil
	}
	f := fin.Unix()
	rows, err := m.opt.DB.QueryContext(ctx, `WITH RECURSIVE h(x) AS (VALUES(?) UNION ALL SELECT x + 3600 FROM h WHERE x + 3600 <= ?)
		SELECT a, count(DISTINCT x / 86400), max(x), coalesce(sum(CASE WHEN x > ? THEN n END), 0)
		FROM h CROSS JOIN heures ON heure = x AND genre = '`+gTotal+`' GROUP BY a`,
		(f-7*86400)/3600*3600, f, f-86400)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var pf string
		var v Vu
		var derniere int64
		if err := rows.Scan(&pf, &v.Jours, &derniere, &v.N24h); err != nil {
			return nil, err
		}
		v.Derniere = time.Unix(derniere, 0)
		out[pf] = v
	}
	return out, rows.Err()
}
