// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// Revue du 19/12, SPEC § 245 : après un redémarrage, les alertes relues
// de la base gardent « Que faire », la valeur oui/non et le sens du seuil,
// même si la machine est muette (pas de nouvelle évaluation vraie).
func TestRestaurerIndicateurs(t *testing.T) {
	ctx := context.Background()
	t0 := time.Now().Truncate(time.Minute).Add(-2 * time.Hour)
	donnees := tsdbTest(t)
	app := donnees.Appender(ctx)
	for ts := t0; ts.Before(t0.Add(20 * time.Minute)); ts = ts.Add(30 * time.Second) {
		_, _ = app.Append(0, labels.FromStrings("__name__", "node_load1", "instance", "a"), ts.UnixMilli(), 5)
		_, _ = app.Append(0, labels.FromStrings("__name__", "mirador_panne", "instance", "a"), ts.UnixMilli(), 1)
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	db := baseTest(t)
	if _, err := Enregistrer(ctx, db, []Regle{
		{Nom: "Charge", Groupe: "hote", Intervalle: Duree(time.Minute), Expr: "node_load1 > 1", Gravite: Critique,
			Active: true, Procedure: "Regarder les processus."},
		{Nom: "Panne", Groupe: "hote", Intervalle: Duree(time.Minute), Expr: "mirador_panne == 1", Gravite: Critique, Active: true},
	}, "test", t0); err != nil {
		t.Fatal(err)
	}
	opt := Options{DB: db, Donnees: donnees, Maintenant: func() time.Time { return t0.Add(-time.Hour) },
		DerniereDonnee: func(string) (time.Time, bool) { return t0.Add(20 * time.Minute), true }}
	avant, err := Nouveau(ctx, opt)
	if err != nil {
		t.Fatal(err)
	}
	avant.EvaluerTout(ctx, t0.Add(10*time.Minute))
	if n := len(avant.EnCours()); n != 2 {
		t.Fatalf("%d alertes", n)
	}
	apres, err := Nouveau(ctx, opt)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range apres.EnCours() {
		switch a.Regle {
		case "Charge":
			if !a.AvecProcedure || !a.AuDessus || a.SansValeur {
				t.Errorf("Charge : procédure %v, au-dessus %v, sans valeur %v", a.AvecProcedure, a.AuDessus, a.SansValeur)
			}
		case "Panne":
			if a.AvecProcedure || !a.SansValeur {
				t.Errorf("Panne : procédure %v, sans valeur %v", a.AvecProcedure, a.SansValeur)
			}
		}
	}
}
