// SPDX-License-Identifier: GPL-3.0-or-later

package fluxbloques

import (
	"context"
	"time"
)

// PortsVises : ports les plus bloqués sur [debut, fin), en paquets ; pays :
// ceux qui viennent de là seulement (SPEC § 516). Une recherche par heure dans
// la clé de la table : les adresses ne sont pas lues.
func (m *Magasin) PortsVises(ctx context.Context, debut, fin time.Time, pays string, max int) ([]Detail, error) {
	if m.opt.DB == nil {
		return nil, nil
	}
	genre := gPort // a : le pare-feu
	if pays != "" {
		genre = gPaysPort // a : le pays
	}
	rows, err := m.opt.DB.QueryContext(ctx, `WITH RECURSIVE h(x) AS (VALUES(?1) UNION ALL SELECT x + 3600 FROM h WHERE x + 3600 <= ?2)
		SELECT b, sum(n), max(x) FROM h CROSS JOIN heures ON heure = x AND genre = ?3 AND (?4 = '' OR a = ?4)
		WHERE b != '`+Autres+`' GROUP BY b ORDER BY 2 DESC, 1 LIMIT ?5`, debut.Unix()/3600*3600, fin.Unix(), genre, pays, max)
	return lireDetails(rows, err)
}
