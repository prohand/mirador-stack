// SPDX-License-Identifier: GPL-3.0-or-later

package crowdsec

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// Vue d'ensemble et alertes rangées par adresse (SPEC § 505). Tout vient de la
// copie locale.

// Groupe : les alertes d'une même adresse.
type Groupe struct {
	Valeur, Pays, Reseau string
	N                    int // alertes
	Evenements           int
	Bannies              int // alertes suivies d'un bannissement
	Debut, Fin           int64
	Scenarios, Machines  []string
}

// ParAdresse : les plus insistantes d'abord.
func (s *Suivi) ParAdresse(ctx context.Context, f Filtre, saut, max int) (l []Groupe, err error) {
	ou, args := f.ou()
	rows, err := s.DB.QueryContext(ctx, `SELECT valeur, max(pays), max(reseau), count(*), sum(n), sum(bannie), min(t), max(fin),
		json_group_array(DISTINCT scenario), json_group_array(DISTINCT machine) FROM alertes WHERE `+ou+` AND valeur != ''
		GROUP BY valeur ORDER BY 4 DESC, 8 DESC, 1 LIMIT ? OFFSET ?`, append(args, max, saut)...) // #nosec G202 -- conditions écrites ici
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var g Groupe
		var sc, ma string
		if err := rows.Scan(&g.Valeur, &g.Pays, &g.Reseau, &g.N, &g.Evenements, &g.Bannies, &g.Debut, &g.Fin, &sc, &ma); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(sc), &g.Scenarios) // écrits par SQLite
		_ = json.Unmarshal([]byte(ma), &g.Machines)
		l = append(l, g)
	}
	return l, rows.Err()
}

// Premiere : date de la plus vieille alerte gardée ; 0 : aucune.
func (s *Suivi) Premiere(ctx context.Context) (int64, error) {
	var t sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT min(t) FROM alertes`).Scan(&t)
	return t.Int64, err
}

// Ecart : une période et celle d'avant, de même durée.
type Ecart struct {
	Nom      string
	N, Avant int
}

// Comparer : par machine ou par scénario, les plus fréquents d'abord.
func (s *Suivi) Comparer(ctx context.Context, par string, debut int64, duree time.Duration) (l []Ecart, err error) {
	if !classements[par] {
		return nil, errClassement
	}
	d := int64(duree / time.Second)
	rows, err := s.DB.QueryContext(ctx, `SELECT `+par+`, sum(t >= ?1), sum(t < ?1) FROM alertes WHERE t >= ?2 AND t < ?3 AND simulee = 0 AND `+par+` != ''
		GROUP BY 1 ORDER BY 2 DESC, 3 DESC, 1`, debut, debut-d, debut+d) // #nosec G202 -- colonne de la liste « classements »
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var e Ecart
		if err := rows.Scan(&e.Nom, &e.N, &e.Avant); err != nil {
			return nil, err
		}
		l = append(l, e)
	}
	return l, rows.Err()
}

// JamaisBannies : adresses vues au moins « seuil » fois sans qu'aucune de leurs
// alertes ne bannisse.
func (s *Suivi) JamaisBannies(ctx context.Context, debut int64, seuil, nb int) (l []Rang, err error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT valeur, count(*), max(pays), max(reseau), max(t) FROM alertes WHERE t >= ? AND simulee = 0
		GROUP BY valeur HAVING count(*) >= ? AND sum(bannie) = 0 ORDER BY 2 DESC, 1 LIMIT ?`, debut, seuil, nb)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r Rang
		if err := rows.Scan(&r.Nom, &r.N, &r.Pays, &r.Reseau, &r.Le); err != nil {
			return nil, err
		}
		l = append(l, r)
	}
	return l, rows.Err()
}
