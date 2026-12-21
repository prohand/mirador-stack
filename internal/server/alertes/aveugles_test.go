// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql/parser"
)

// Ce qu'il faut à une règle pour pouvoir sonner (SPEC § 276).
func TestPeutVoir(t *testing.T) {
	for expr, attendu := range map[string]bool{
		`a > 1`:                         true,
		`x > 1`:                         false,
		`a / x > 1`:                     false,
		`a > 1 or x > 1`:                true,
		`x > 1 or a > 1`:                true,
		`x > 1 or y > 1`:                false,
		`a and x`:                       false,
		`a unless x`:                    true,
		`x unless a`:                    false,
		`absent(x)`:                     true,
		`absent_over_time(x[5m])`:       true,
		`sum by (i) (rate(x[5m])) > 0`:  false,
		`max_over_time((x > 1)[1h:5m])`: false,
		`time() - a > 3`:                true,
		`-x < 0`:                        false,
	} {
		e, err := AnalyserExpr(expr)
		if err != nil {
			t.Fatal(expr, err)
		}
		voit, err := peutVoir(e, func(vs *parser.VectorSelector) (bool, error) { return vs.Name == "a", nil })
		if err != nil || voit != attendu {
			t.Errorf("%s : %v (%v), attendu %v", expr, voit, err, attendu)
		}
	}
}

// Perdue, jamais reçue, vue ; machine retirée ou muette ; mesures du
// serveur et mesures absentes quand tout va bien.
func TestReglesAveugles(t *testing.T) {
	ctx := context.Background()
	maintenant := time.Now().Truncate(time.Minute)
	donnees := tsdbTest(t)
	jours := func(n float64) time.Time { return maintenant.Add(-time.Duration(n * 24 * float64(time.Hour))) }
	type serie struct {
		nom, inst  string
		debut, fin time.Time
	}
	app := donnees.Appender(ctx)
	// Dans l'ordre du temps : le stockage de test refuse les points anciens.
	series := []serie{
		{"vue", "a", jours(6), maintenant},
		{"perdue", "a", jours(6), jours(2.5)},  // « a » envoie encore le reste
		{"eteinte", "m", jours(6), jours(2.5)}, // « m » ne répond plus du tout
		{"retiree", "z", jours(6), maintenant}, // « z » n'est plus dans le parc
		{"up", "a", jours(6), maintenant},      // job="autre"
	}
	for ts := jours(6); !ts.After(maintenant); ts = ts.Add(30 * time.Minute) {
		for _, s := range series {
			if ts.Before(s.debut) || ts.After(s.fin) {
				continue
			}
			if _, err := app.Append(0, labels.FromStrings("__name__", s.nom, "instance", s.inst, "job", "autre", "state", "ok"), ts.UnixMilli(), 1); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	db := baseTest(t)
	exprs := map[string]string{
		"Vue": `vue > 1`, "Filtre": `vue{state="failed"} == 1`, "Perdue": `perdue > 1`, "Jamais": `jamais / vue > 1`,
		"Renommee": `vue{instance="ancien"} > 1`, "Eteinte": `eteinte > 1`, "Retiree": `retiree > 1`,
		"Job": `up{job="bmc"} == 0`, "Serveur": `mirador_serveur_x > 1`, "Instantane": `time() - mirador_invite_instantane_plus_ancien_horodatage > 9`,
		"Importee": `jamais > 1`, "Ou": `jamais > 1 or vue > 1`,
	}
	var rs []Regle
	for nom, e := range exprs {
		rs = append(rs, Regle{Nom: nom, Groupe: "g", Intervalle: Duree(time.Minute), Expr: e, Gravite: Critique, Active: true})
	}
	rs = append(rs, Regle{Nom: "Coupee", Groupe: "g", Intervalle: Duree(time.Minute), Expr: "jamais > 1", Gravite: Critique})
	if _, err := Enregistrer(ctx, db, rs, "test", maintenant); err != nil {
		t.Fatal(err)
	}
	horloge := maintenant
	m, err := Nouveau(ctx, Options{DB: db, Donnees: donnees, Maintenant: func() time.Time { return horloge },
		DerniereDonnee: func(i string) (time.Time, bool) {
			if i == "m" {
				return jours(2.5), true
			}
			return maintenant, true
		},
		Machines:      func(context.Context) (map[string]bool, error) { return map[string]bool{"a": true, "m": true}, nil },
		Remplacees:    func(r string) bool { return r == "Importee" },
		MesureServeur: func(n string) bool { return strings.HasPrefix(n, "mirador_serveur_") }})
	if err != nil {
		t.Fatal(err)
	}
	res, err := m.Aveugles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	attendu := map[string]RegleAveugle{
		"Perdue":   {Jours: 2, Manque: []string{"perdue"}},
		"Jamais":   {Manque: []string{"jamais"}},
		"Renommee": {Manque: []string{`vue{instance="ancien"}`}},
		"Retiree":  {Manque: []string{"retiree"}},
		"Job":      {Manque: []string{`up{job="bmc"}`}},
	}
	if !reflect.DeepEqual(res, attendu) {
		t.Errorf("reçu    %+v\nattendu %+v", res, attendu)
	}
	// Gardé 10 min, recalculé dès qu'une règle change.
	if _, err := Enregistrer(ctx, db, []Regle{{Nom: "Perdue", Groupe: "g", Intervalle: Duree(time.Minute), Expr: "vue > 1", Gravite: Critique, Active: true}}, "test", maintenant); err != nil {
		t.Fatal(err)
	}
	if err := m.Recharger(ctx); err != nil {
		t.Fatal(err)
	}
	if res, _ = m.Aveugles(ctx); len(res) != len(attendu)-1 {
		t.Errorf("règle corrigée : %+v", res)
	}
}
