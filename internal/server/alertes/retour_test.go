// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// Expression de retour (SPEC § 224.11) : seuil déplacé dans le bon sens,
// modificateurs de correspondance gardés, refus sans comparaison.
func TestExprRetour(t *testing.T) {
	for expr, attendu := range map[string]string{
		`cpu > 90`:           `cpu > (90) - 5`,
		`libre < 10`:         `libre < (10) + 5`,
		`(cpu >= 90) and up`: `(cpu >= (90) - 5) and up`,
		`a > on (instance) group_left () max by (instance) (p)`: `a > on (instance) group_left () (max by (instance) (p)) - 5`,
	} {
		v, err := ExprRetour(expr, 5)
		if err != nil || v != attendu {
			t.Errorf("%s → %q (%v), attendu %q", expr, v, err, attendu)
		}
	}
	for _, expr := range []string{`up == 0`, `cpu > bool 90`, `absent(up)`, `rate(x[5m])`} {
		if _, err := ExprRetour(expr, 5); err == nil {
			t.Errorf("%s : accepté", expr)
		}
	}
	r := Regle{Nom: "R", Groupe: "g", Intervalle: Duree(time.Minute), Expr: `up == 0`, Gravite: Info, MargeRetour: 2}
	if _, err := r.Valider(); err == nil || !strings.Contains(err.Error(), "marge de retour") {
		t.Errorf("marge sur une règle oui/non : %v", err)
	}
	r.Expr, r.MargeRetour = `cpu > 90`, -1
	if _, err := r.Valider(); err == nil {
		t.Error("marge négative acceptée")
	}
}

// Une valeur qui oscille entre 88 et 92 autour du seuil 90 : sans marge,
// l'alerte s'ouvre et se ferme ; avec une marge de 5, elle reste ouverte
// jusqu'à ce que la valeur passe sous 85.
func TestMargeRetourMoteur(t *testing.T) {
	ctx := context.Background()
	for _, marge := range []float64{0, 5} {
		db := baseTest(t)
		donnees := tsdbTest(t)
		t0 := time.Now().Truncate(time.Minute).Add(-time.Hour)
		if _, err := Enregistrer(ctx, db, []Regle{{Nom: "CpuEleve", Groupe: "g", Intervalle: Duree(time.Minute), Expr: `cpu > 90`,
			Gravite: Avertissement, Active: true, MargeRetour: marge}}, "test", t0); err != nil {
			t.Fatal(err)
		}
		valeurs := []float64{92, 88, 91, 87, 80}
		ecrirePoints(t, donnees, labels.FromStrings("__name__", "cpu", "instance", "a"), t0, t0.Add(5*time.Minute), time.Minute,
			func(x time.Time) float64 { return valeurs[min(int(x.Sub(t0)/time.Minute), len(valeurs)-1)] })
		rec := &recepteurTest{}
		m, err := Nouveau(ctx, Options{DB: db, Donnees: donnees, Recepteur: rec})
		if err != nil {
			t.Fatal(err)
		}
		m.debut = t0.Add(-time.Hour)
		var types []string
		for i := range valeurs {
			m.EvaluerTout(ctx, t0.Add(time.Duration(i)*time.Minute+time.Second))
			for _, e := range rec.vider() {
				types = append(types, e.Type)
			}
		}
		attendu := "debut fin debut fin" // sans marge : ouverte, fermée, rouverte, refermée
		if marge > 0 {
			attendu = "debut fin" // une seule alerte, fermée à 80 (sous 85)
		}
		if got := strings.Join(types, " "); got != attendu {
			t.Errorf("marge %g : %q, attendu %q", marge, got, attendu)
		}
	}
}

func TestExprAuDessus(t *testing.T) {
	for expr, attendu := range map[string]bool{
		`cpu > 90`:                           true,
		`(disque >= 0.9) and on(instance) x`: true,
		`libre < 10`:                         false,
		`up == 0`:                            false,
		`cpu > bool 90`:                      false,
	} {
		if ExprAuDessus(expr) != attendu {
			t.Errorf("%s : %v attendu", expr, attendu)
		}
	}
}
