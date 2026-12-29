// SPDX-License-Identifier: GPL-3.0-or-later

package fluxbloques

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"
)

// PortBloque : ce qu'un pare-feu a arrêté d'une adresse (SPEC § 543).
type PortBloque struct {
	PareFeu string
	Port    string // « tcp/22 » ; vide : ports pas notés un par un
	Regle   string // règle ou préfixe du journal, s'il y en a un
	N       int64
	Le      int64 // dernière heure, en s
}

// garderDetails : pour les adresses les plus bloquées de l'heure, leurs ports
// les plus visés.
func garderDetails(ips, details map[paire]int) map[paire]int {
	if len(details) == 0 {
		return nil
	}
	total := map[string]int{}
	for k, n := range ips {
		total[k.a] += n
	}
	adresses := make([]string, 0, len(total))
	for ip := range total {
		adresses = append(adresses, ip)
	}
	slices.SortFunc(adresses, func(a, b string) int { return cmp.Or(cmp.Compare(total[b], total[a]), cmp.Compare(a, b)) })
	par := map[string][]paire{}
	for _, ip := range adresses[:min(len(adresses), garderDetailAdresses)] {
		par[ip] = nil
	}
	for k := range details {
		if l, ok := par[k.a]; ok {
			par[k.a] = append(l, k)
		}
	}
	out := map[paire]int{}
	for _, l := range par {
		slices.SortFunc(l, func(a, b paire) int { return cmp.Or(cmp.Compare(details[b], details[a]), cmp.Compare(a.b, b.b)) })
		for _, k := range l[:min(len(l), garderDetail)] {
			out[k] = details[k]
		}
	}
	return out
}

// PortsAdresse : ce qui a été bloqué d'une adresse, pare-feu par pare-feu
// (les plus touchés d'abord), max ports pour chacun. La somme est celle de
// ParPareFeu : ce qui n'a pas été noté port par port est dans une ligne sans
// port. Même lecture par la clé que ParPareFeu.
func (m *Magasin) PortsAdresse(ctx context.Context, ip string, debut, fin time.Time, max int) ([]PortBloque, error) {
	totaux, err := m.ParPareFeu(ctx, ip, debut, fin)
	if err != nil || len(totaux) == 0 {
		return nil, err
	}
	rows, err := m.opt.DB.QueryContext(ctx, `WITH RECURSIVE h(x) AS (VALUES(?) UNION ALL SELECT x + 3600 FROM h WHERE x + 3600 <= ?)
		SELECT b, sum(n), max(x) FROM h CROSS JOIN heures ON heure = x AND genre = '`+gDetail+`' AND a = ? GROUP BY b ORDER BY 2 DESC, 1`,
		debut.Unix()/3600*3600, fin.Unix(), ip)
	l, err := lireDetails(rows, err)
	if err != nil {
		return nil, err
	}
	par := map[string][]PortBloque{}
	for _, d := range l {
		pf, reste, _ := strings.Cut(d.Nom, SepChemin)
		port, regle, _ := strings.Cut(reste, SepChemin)
		if len(par[pf]) < max {
			par[pf] = append(par[pf], PortBloque{PareFeu: pf, Port: port, Regle: regle, N: d.N, Le: d.Le})
		}
	}
	var out []PortBloque
	for _, t := range totaux {
		reste := PortBloque{PareFeu: t.Nom, N: t.N, Le: t.Le}
		for _, p := range par[t.Nom] {
			out = append(out, p)
			reste.N -= p.N
		}
		if reste.N > 0 {
			out = append(out, reste)
		}
	}
	return out, nil
}
