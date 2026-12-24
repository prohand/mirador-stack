// SPDX-License-Identifier: GPL-3.0-or-later

package fluxbloques

import (
	"context"
	"time"
)

// Insistantes : adresses bloquées sur [debut, fin) par au moins minPF
// pare-feu différents, ou au moins minN fois en tout (liste de blocage,
// demande du 27/11). Lu dans les heures écrites (adresses gardées 7 jours) ;
// les plus bloquées d'abord, max au plus. Compte.PareFeux : nombre de
// pare-feu. Adresses avec zone (« % ») laissées de côté : jamais publiées,
// elles ne prennent pas la place des autres.
func (m *Magasin) Insistantes(ctx context.Context, debut, fin time.Time, minPF, minN, max int) ([]Compte, error) {
	if m.opt.DB == nil {
		return nil, nil
	}
	rows, err := m.opt.DB.QueryContext(ctx, `SELECT a, count(DISTINCT b), sum(n) FROM heures
		WHERE genre = 'i' AND heure >= ? AND heure < ? AND instr(a, '%') = 0 GROUP BY a
		HAVING count(DISTINCT b) >= ? OR sum(n) >= ? ORDER BY 3 DESC LIMIT ?`,
		debut.Unix()/3600*3600, fin.Unix(), minPF, minN, max)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Compte
	for rows.Next() {
		var c Compte
		if err := rows.Scan(&c.Nom, &c.PareFeux, &c.N); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Adresse : blocages d'une seule adresse sur la période (recherche dans la
// liste de blocage, SPEC § 328).
func (m *Magasin) Adresse(ctx context.Context, ip string, debut, fin time.Time) (c Compte, err error) {
	if m.opt.DB == nil {
		return c, nil
	}
	c.Nom = ip
	err = m.opt.DB.QueryRowContext(ctx, `SELECT count(DISTINCT b), coalesce(sum(n), 0) FROM heures
		WHERE genre = 'i' AND a = ? AND heure >= ? AND heure < ?`, ip, debut.Unix()/3600*3600, fin.Unix()).Scan(&c.PareFeux, &c.N)
	return c, err
}
