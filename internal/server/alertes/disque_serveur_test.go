// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// SPEC § 506 : un saut unique ne fait pas d'alerte, un remplissage continu si.
func TestServeurDisqueSeRemplitVite(t *testing.T) {
	const go1, libre = 1 << 30, 17.6 * (1 << 30) // la place libre du serveur d'où vient ce retour
	fin := time.Now().Truncate(time.Minute)
	heures := func(x time.Time) float64 { return x.Sub(fin.Add(-7 * time.Hour)).Hours() } // 0 à 7
	saut := func(quand, taille float64) func(time.Time) float64 {
		return func(x time.Time) float64 {
			if heures(x) >= quand {
				return libre - taille*go1
			}
			return libre
		}
	}
	for _, c := range []struct {
		quoi          string
		v             func(time.Time) float64
		avant, alerte bool // l'ancienne règle, celle d'aujourd'hui
	}{
		{"rien ne bouge", saut(99, 0), false, false},
		{"1,2 Go d'un coup", saut(4, 1.2), true, false},
		{"5 Go d'un coup, il y a peu", saut(6.5, 5), true, false},
		{"5 Go d'un coup, au changement de tranche", saut(5, 5), true, false},
		{"2 Go en vingt minutes", func(x time.Time) float64 { return libre - 2*go1*min(1, max(0, (heures(x)-3)*3)) }, true, false},
		{"400 Mo par heure, sans arrêt", func(x time.Time) float64 { return libre - 0.4*go1*heures(x) }, true, true},
		{"100 Mo par heure : 7 jours devant soi", func(x time.Time) float64 { return libre - 0.1*go1*heures(x) }, false, false},
	} {
		db := tsdbTest(t)
		ecrirePoints(t, db, labels.FromStrings("__name__", "mirador_disque_libre_octets", "instance", "mirador-server"), fin.Add(-7*time.Hour), fin, time.Minute, c.v)
		for expr, attendu := range map[string]bool{exprServeurDisque506: c.avant, exprServeurDisque: c.alerte} {
			ech, err := NouveauLecteur(db, nil).Instant(context.Background(), expr, fin)
			if err != nil || (len(ech) > 0) != attendu {
				t.Errorf("%s : %d alerte(s), attendu %v, %v\n%s", c.quoi, len(ech), attendu, err, expr)
			}
		}
	}

	// Une règle déjà posée est corrigée une fois, textes compris.
	ctx, db := context.Background(), baseTest(t)
	r := regleFournie(t, "ServeurDisqueSeRemplitVite")
	r.Expr, r.Description = exprServeurDisque506, descrServeurDisque506
	if _, err := Enregistrer(ctx, db, []Regle{r}, "test", fin); err != nil {
		t.Fatal(err)
	}
	if _, err := CorrigerRegles(ctx, db, fin); err != nil {
		t.Fatal(err)
	}
	if l, _ := ListerRegles(ctx, db); l[0].Expr != exprServeurDisque || l[0].Description != descrServeurDisque || l[0].Pour != r.Pour {
		t.Errorf("pas corrigée : %+v", l[0])
	}
	if n, err := CorrigerRegles(ctx, db, fin); err != nil || n != 0 {
		t.Errorf("corrigée deux fois : %d %v", n, err)
	}
}
