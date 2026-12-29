// SPDX-License-Identifier: GPL-3.0-or-later

package fluxbloques

import (
	"context"
	"database/sql"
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

// ChaqueAdresse : toutes les adresses bloquées sur [debut, fin), les plus
// bloquées d'abord, une par une : jamais toutes en mémoire (SPEC § 510).
func (m *Magasin) ChaqueAdresse(ctx context.Context, debut, fin time.Time, f func(ip string, n int)) error {
	if m.opt.DB == nil {
		return nil
	}
	rows, err := m.opt.DB.QueryContext(ctx, `SELECT a, sum(n) FROM heures
		WHERE genre = 'i' AND heure >= ? AND heure < ? AND instr(a, '%') = 0 GROUP BY a ORDER BY 2 DESC, 1`,
		debut.Unix()/3600*3600, fin.Unix())
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var ip string
		var n int
		if err := rows.Scan(&ip, &n); err != nil {
			return err
		}
		f(ip, n)
	}
	return rows.Err()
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

// Detail : ce qu'une adresse a fait sur un pare-feu (ou une machine).
type Detail struct {
	Nom string
	N   int64
	Le  int64 // dernière heure (ou dernier jour) avec quelque chose, en s
}

// ParPareFeu : blocages d'une adresse, pare-feu par pare-feu (page d'une
// adresse, SPEC § 349). Une recherche par heure dans la clé de la table : les
// lignes des autres adresses ne sont pas lues.
func (m *Magasin) ParPareFeu(ctx context.Context, ip string, debut, fin time.Time) ([]Detail, error) {
	if m.opt.DB == nil {
		return nil, nil
	}
	rows, err := m.opt.DB.QueryContext(ctx, `WITH RECURSIVE h(x) AS (VALUES(?) UNION ALL SELECT x + 3600 FROM h WHERE x + 3600 <= ?)
		SELECT b, sum(n), max(x) FROM h CROSS JOIN heures ON heure = x AND genre = '`+gIP+`' AND a = ? GROUP BY b ORDER BY 2 DESC, 1 LIMIT 50`,
		debut.Unix()/3600*3600, fin.Unix(), ip)
	return lireDetails(rows, err)
}

// ParMachine : connexions SSH ratées depuis une adresse, machine par machine.
func (e *EchecsSSH) ParMachine(ctx context.Context, ip string, debut time.Time) ([]Detail, error) {
	rows, err := e.DB.QueryContext(ctx, `SELECT machine, sum(n), max(jour) FROM ssh_echecs WHERE jour >= ? AND ip = ?
		GROUP BY machine ORDER BY 2 DESC, 1 LIMIT 50`, debut.Unix()/secondesDuJour*secondesDuJour, ip)
	return lireDetails(rows, err)
}

// ParJour : paquets bloqués par jour (AAAA-MM-JJ, UTC), toutes adresses
// comprises (SPEC § 350). Une recherche par heure dans la clé de la table.
func (m *Magasin) ParJour(ctx context.Context, debut, fin time.Time) (map[string]int64, error) {
	if m.opt.DB == nil {
		return nil, nil
	}
	rows, err := m.opt.DB.QueryContext(ctx, `WITH RECURSIVE h(x) AS (VALUES(?) UNION ALL SELECT x + 3600 FROM h WHERE x + 3600 <= ?)
		SELECT date(x, 'unixepoch'), sum(n), max(x) FROM h CROSS JOIN heures ON heure = x AND genre = '`+gTotal+`' GROUP BY 1`,
		debut.Unix()/3600*3600, fin.Unix())
	return parJour(lireDetails(rows, err))
}

// ParJour : connexions SSH ratées par jour, celles pas encore écrites comprises.
func (e *EchecsSSH) ParJour(ctx context.Context, debut time.Time) (map[string]int64, error) {
	rows, err := e.DB.QueryContext(ctx, `SELECT date(jour, 'unixepoch'), sum(n), jour FROM ssh_echecs WHERE jour >= ? GROUP BY jour`,
		debut.Unix()/secondesDuJour*secondesDuJour)
	out, err := parJour(lireDetails(rows, err))
	if err != nil {
		return nil, err
	}
	auj := e.Maintenant().UTC().Format(time.DateOnly)
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, n := range e.attente {
		out[auj] += int64(n)
	}
	return out, nil
}

func parJour(l []Detail, err error) (map[string]int64, error) {
	out := map[string]int64{}
	for _, d := range l {
		out[d.Nom] = d.N
	}
	return out, err
}

func lireDetails(rows *sql.Rows, err error) ([]Detail, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Detail
	for rows.Next() {
		var d Detail
		if err := rows.Scan(&d.Nom, &d.N, &d.Le); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ChaquePareFeu : chaque adresse bloquée sur [debut, fin), une fois par
// pare-feu (SPEC § 515).
func (m *Magasin) ChaquePareFeu(ctx context.Context, debut, fin time.Time, f func(ip, pareFeu string)) error {
	if m.opt.DB == nil {
		return nil
	}
	rows, err := m.opt.DB.QueryContext(ctx, `SELECT DISTINCT a, b FROM heures WHERE genre = 'i' AND heure >= ? AND heure < ?`,
		debut.Unix()/3600*3600, fin.Unix())
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var ip, pf string
		if err := rows.Scan(&ip, &pf); err != nil {
			return err
		}
		f(ip, pf)
	}
	return rows.Err()
}
