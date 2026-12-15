// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"sort"
	"strings"
	"testing"
	"time"
)

// Règles à longue fenêtre et longue attente évaluées moins souvent (SPEC
// § 222) ; les règles rapides ne bougent pas.
func TestIntervalleEffectif(t *testing.T) {
	cas := []struct {
		expr     string
		iv, pour time.Duration
		attendu  time.Duration
		pourquoi string
	}{
		{`ssl_certs_found_total == 0 and max_over_time(ssl_certs_found_total[7d]) > 0`, time.Minute, time.Hour, 5 * time.Minute, "7 j, attente 1 h"},
		{`predict_linear(x[12h], 4*24*3600) < 0`, time.Minute, time.Hour, 5 * time.Minute, "12 h, attente 1 h"},
		{`predict_linear(x[12h], 4*24*3600) < 0`, time.Minute, 15 * time.Minute, 150 * time.Second, "attente 15 min : un sixième"},
		{`predict_linear(x[12h], 4*24*3600) < 0`, 10 * time.Minute, time.Hour, 10 * time.Minute, "intervalle choisi plus long : gardé"},
		{`min by (instance) (lag(node_uname_info[1d])) > 60`, time.Minute, 0, time.Minute, "machine muette : rapide"},
		{`min by (instance) (lag(node_uname_info[1d])) > 60`, time.Minute, 5 * time.Minute, time.Minute, "attente courte"},
		{`pf_entries > 5 * avg_over_time(pf_entries[7d])`, time.Minute, 0, time.Minute, "pic sans attente"},
		{`increase(x[1h]) > 5`, time.Minute, time.Hour, time.Minute, "fenêtre courte"},
		{`max_over_time(x[1h:5m] offset 1d) > 0`, 30 * time.Second, time.Hour, 30 * time.Second, "sous-requête de 1 h, le décalage ne compte pas"},
		{`max_over_time(x[6h:5m]) > 0`, 30 * time.Second, 30 * time.Minute, 5 * time.Minute, "sous-requête de 6 h"},
	}
	for _, c := range cas {
		r := Regle{Nom: "R", Expr: c.expr, Intervalle: Duree(c.iv), Pour: Duree(c.pour), Gravite: "warning", Groupe: "essai"}
		e, err := r.Valider()
		if err != nil {
			t.Fatalf("%s : %v", c.expr, err)
		}
		if got := intervalleEffectif(r, e); got != c.attendu {
			t.Errorf("%s (%s) : %s, attendu %s", c.expr, c.pourquoi, got, c.attendu)
		}
	}
}

// Règles réelles (importées + mirador) : liste de celles qui passent à un
// rythme plus lent, pour la relire d'un coup d'œil ; AgentMuet reste rapide.
func TestIntervalleEffectifReglesReelles(t *testing.T) {
	var allongees []string
	for _, r := range reglesBanc(t) {
		e, err := r.Valider()
		if err != nil {
			t.Fatalf("%s : %v", r.Nom, err)
		}
		if iv := intervalleEffectif(r, e); iv != time.Duration(r.Intervalle) {
			allongees = append(allongees, r.Nom+" "+time.Duration(r.Intervalle).String()+"→"+iv.String())
			if r.Nom == "AgentMuet" || strings.Contains(r.Expr, "lag(") {
				t.Errorf("%s ralentie", r.Nom)
			}
		}
	}
	sort.Strings(allongees)
	t.Logf("%d règle(s) allongée(s) : %s", len(allongees), strings.Join(allongees, ", "))
	if len(allongees) == 0 {
		t.Fatal("aucune règle allongée")
	}
}
