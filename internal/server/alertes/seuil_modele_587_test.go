// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// Une nouvelle version de Mirador apporte un seuil que le serveur n'a pas
// encore écrit : l'alerte en cours ne se ferme pas pour repartir aussitôt
// (deux messages), SPEC § 587.
func TestSeuilDeModelePasEncoreEcrit(t *testing.T) {
	ctx := context.Background()
	t0 := time.Now().Truncate(time.Minute).Add(-time.Hour)
	db, donnees := baseTest(t), tsdbTest(t)
	maj := t0.Add(10 * time.Minute)
	app := donnees.Appender(ctx)
	for ts := t0; ts.Before(t0.Add(20 * time.Minute)); ts = ts.Add(30 * time.Second) {
		_, _ = app.Append(0, labels.FromStrings("__name__", "cpu", "instance", "fw"), ts.UnixMilli(), 95)
		if ts.After(maj.Add(time.Minute)) {
			_, _ = app.Append(0, labels.FromStrings("__name__", SerieSeuilModele, "instance", "fw"), ts.UnixMilli(), 90)
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	regle := func(expr string) {
		if _, err := Enregistrer(ctx, db, []Regle{{Nom: "Cpu", Expr: expr, Gravite: Avertissement, Active: true}}, "test", t0); err != nil {
			t.Fatal(err)
		}
	}
	horloge := t0
	moteur := func() *Moteur {
		m, err := Nouveau(ctx, Options{DB: db, Donnees: donnees, Maintenant: func() time.Time { return horloge },
			DerniereDonnee: func(string) (time.Time, bool) { return horloge, true }})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	regle("cpu > 90")
	m := moteur()
	m.debut = t0.Add(-time.Hour)
	if evs := m.EvaluerTout(ctx, t0.Add(5*time.Minute)); len(evs) != 1 || evs[0].Type != "debut" {
		t.Fatalf("début : %+v", evs)
	}
	regle("cpu > on (instance) group_left () " + SerieSeuilModele)
	horloge = maj
	m = moteur()
	for d := time.Duration(0); d <= 8*time.Minute; d += time.Minute {
		horloge = maj.Add(d)
		if evs := m.EvaluerTout(ctx, horloge); len(evs) != 0 {
			t.Fatalf("%v après la mise à jour : %+v", d, evs)
		}
	}
	if ec := m.EnCours(); len(ec) != 1 || ec[0].Etat != Active {
		t.Fatalf("alerte perdue : %+v", ec)
	}
}
