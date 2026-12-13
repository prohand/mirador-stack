// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// LienPlusLent (SPEC § 214.6) : seul le port branché retombé sous sa
// vitesse habituelle sonne ; ni un port débranché, ni un port stable, ni
// un port à 0 (en train de négocier).
func TestLienPlusLent(t *testing.T) {
	ctx := context.Background()
	donnees := tsdbTest(t)
	fin := time.Now().Truncate(time.Minute)
	debut := fin.Add(-2 * time.Hour)
	// port, vitesse avant, vitesse depuis 30 min, état (1 branché, 2 débranché)
	ports := []struct {
		nom string
		p   [3]float64
	}{
		{"ge-0/0/1", [3]float64{1000, 100, 1}},  // retombé à 100 : alerte
		{"ge-0/0/2", [3]float64{1000, 1000, 1}}, // stable
		{"ge-0/0/3", [3]float64{1000, 10, 2}},   // débranché
		{"ge-0/0/4", [3]float64{10000, 0, 1}},   // en train de négocier
		{"ge-0/0/5", [3]float64{100, 1000, 1}},  // plus rapide qu'avant
	}
	app := donnees.Appender(ctx)
	for ts := debut; !ts.After(fin); ts = ts.Add(time.Minute) {
		for i, x := range ports {
			nom, p := x.nom, x.p
			v := p[0]
			if fin.Sub(ts) <= 30*time.Minute {
				v = p[1]
			}
			etq := func(metrique string) labels.Labels {
				return labels.FromStrings("__name__", metrique, "instance", "sw-coeur", "job", "snmp",
					"ifName", nom, "ifIndex", string(rune('1'+i)))
			}
			_, _ = app.Append(0, etq("ifHighSpeed"), ts.UnixMilli(), v)
			_, _ = app.Append(0, etq("ifOperStatus"), ts.UnixMilli(), p[2])
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	m, err := Nouveau(ctx, Options{DB: baseTest(t), Donnees: donnees})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AnalyserExpr(exprLienPlusLent); err != nil {
		t.Fatal(err)
	}
	res, err := m.requete(ctx, exprLienPlusLent, fin)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].etq.Get("ifName") != "ge-0/0/1" || res[0].valeur != 100 {
		t.Fatalf("ports en alerte : %v", res)
	}
	// Étiquettes utilisées par le schéma réseau.
	if res[0].etq.Get("instance") != "sw-coeur" {
		t.Error("étiquette instance perdue")
	}
	trouve := false
	for _, r := range ReglesMirador() {
		if r.Nom == "LienPlusLent" {
			trouve = r.Active && r.Expr == exprLienPlusLent
		}
	}
	if !trouve {
		t.Error("règle LienPlusLent absente ou inactive")
	}
}
