// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
)

// SPEC § 523 : une courbe redemandée dans les 10 s n'est pas recalculée ;
// jamais pour un compte limité.
func TestCourbesGardees(t *testing.T) {
	b := nouveauBanc(t)
	db := b.metriquesSimulees(t, []serieTest{{[]string{"__name__", "up", "instance", "web1"}, constante(1)}})
	b.c.lecteur = alertes.NouveauLecteur(avecNomsAnciens(db, b.c.anciensNoms, b.c.machinesRetirees), nil) // comme en production
	rs := []Requete{{ID: "A", Expr: "up", Legende: "{{instance}}"}}
	ctx, q := context.Background(), b.h.maintenant()
	un := b.c.courbe(ctx, rs, "", nil, time.Hour, q)
	if len(un.Series) != 1 || un.Series[0].Nom != "web1" {
		t.Fatalf("courbe : %d séries", len(un.Series))
	}
	un.Series[0].Nom = "changé par une page"

	app := db.Appender(ctx)
	_, _ = app.Append(0, labels.FromStrings("__name__", "up", "instance", "web2"), q.UnixMilli(), 1)
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	if deux := b.c.courbe(ctx, rs, "", nil, time.Hour, q); len(deux.Series) != 1 || deux.Series[0].Nom != "web1" {
		t.Errorf("reprise : %d séries", len(deux.Series))
	}
	// Autre période, autre légende, autre unité : autre courbe.
	if n := len(b.c.courbe(ctx, rs, "", nil, 2*time.Hour, q).Series); n != 2 {
		t.Errorf("autre période : %d séries", n)
	}
	if n := len(b.c.courbe(ctx, rs, "o", nil, time.Hour, q).Series); n != 2 {
		t.Errorf("autre unité : %d séries", n)
	}
	// Compte limité : ni reprise, ni gardée.
	avant := len(b.c.courbes.l)
	limite := avecPerimetre(ctx, &perimetreReq{machines: map[string]bool{"web2": true}, noms: []string{"web2"}})
	if j := b.c.courbe(limite, rs, "", nil, time.Hour, q); len(j.Series) != 1 || j.Series[0].Nom != "web2" {
		t.Errorf("compte limité : %d séries, attendu web2 seule", len(j.Series))
	}
	if len(b.c.courbes.l) != avant {
		t.Error("courbe d'un compte limité gardée")
	}
}

// Oubliée après 10 s, et place limitée.
func TestCourbesGardeesPlace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var g courbesGardees
		j := jsonCourbe{X: make([]int64, 1000), Series: []jsonSerie{{V: make([]*float64, 49_000)}}}
		for i := range 6 {
			g.garder(fmt.Sprint(i), j)
		}
		compte := func() (int, int) {
			g.mu.Lock()
			defer g.mu.Unlock()
			return len(g.l), g.valeurs
		}
		if n, v := compte(); n != 4 || v != maxValeursGardees {
			t.Errorf("%d courbes, %d points", n, v)
		}
		time.Sleep(dureeCourbeGardee + time.Second)
		synctest.Wait()
		if n, v := compte(); n != 0 || v != 0 {
			t.Errorf("après 10 s : %d courbes, %d points", n, v)
		}
	})
}
