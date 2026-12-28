// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/server/alertes"
)

// mesuresPassees : un banc dont la base accepte des points des sept derniers
// jours ; valeur donne la mesure de chaque minute.
func mesuresPassees(tb *testing.T, b *banc, jours int, machines []string, valeur func(m int, t time.Time) float64) {
	tb.Helper()
	o := tsdb.DefaultOptions()
	o.OutOfOrderTimeWindow = (30 * 24 * time.Hour).Milliseconds()
	db, err := tsdb.Open(tb.TempDir(), nil, nil, o, nil)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = db.Close() })
	// Sept jours écrits d'un coup dans une base vide : le rangement lancé en
	// même temps par Prometheus peut le faire planter (course connue dans
	// ChunkDiskMapper.Truncate, seulement avant le tout premier fichier).
	db.DisableCompactions()
	fin := b.h.maintenant()
	for m, nom := range machines {
		app := db.Appender(tb.Context())
		ls := labels.FromStrings("__name__", "essai", "instance", nom)
		for t := fin.Add(-time.Duration(jours) * unJour); !t.After(fin); t = t.Add(time.Minute) {
			if _, err := app.Append(0, ls, t.UnixMilli(), valeur(m, t)); err != nil {
				tb.Fatal(err)
			}
		}
		if err := app.Commit(); err != nil {
			tb.Fatal(err)
		}
	}
	b.c.lecteur = alertes.NouveauLecteur(db, nil)
}

// Essai d'une règle sur 24 h et sur 7 jours (SPEC § 428).
func TestEssaiRegle(t *testing.T) {
	b := nouveauBanc(t)
	fin := b.h.maintenant()
	// srv1 : une demi-heure au-dessus chaque jour, douze heures avant
	// l'heure de l'essai. srv2 : une seule fois, à cheval sur deux jours
	// lus séparément : ne doit compter qu'une fois. srv3 : trop court.
	mesuresPassees(t, b, 7, []string{"srv1", "srv2", "srv3"}, func(m int, x time.Time) float64 {
		avant := fin.Sub(x)
		switch {
		case m == 0 && avant%unJour >= 12*time.Hour && avant%unJour < 12*time.Hour+30*time.Minute:
			return 95
		case m == 1 && avant > 3*unJour-20*time.Minute && avant < 3*unJour+20*time.Minute:
			return 99
		case m == 2 && avant%unJour >= 6*time.Hour && avant%unJour < 6*time.Hour+3*time.Minute:
			return 97
		}
		return 10
	})
	r := alertes.Regle{Nom: "Essai", Expr: "essai > 90", Intervalle: alertes.Duree(time.Minute), Pour: alertes.Duree(10 * time.Minute)}

	jour := b.c.essayerRegle(t.Context(), r, 1, fin)
	if jour.Erreur != "" || jour.Fois != 1 || len(jour.Declenchements) != 1 || jour.Declenchements[0].Machine != "srv1" {
		t.Fatalf("24 h : %+v", jour)
	}
	sem := b.c.essayerRegle(t.Context(), r, 7, fin)
	if sem.Erreur != "" || sem.Fois != 8 || sem.Series != 3 || sem.Pas != time.Minute {
		t.Fatalf("7 jours : %+v", sem)
	}
	if d := sem.Declenchements; len(d) != 2 || d[0].Machine != "srv1" || d[0].Fois != 7 || d[1].Machine != "srv2" || d[1].Fois != 1 ||
		d[1].Total < 38*time.Minute || d[1].Total > 41*time.Minute || d[1].ValeurMax != 99 {
		t.Errorf("déclenchements : %+v", d)
	}
	// Durée plus courte : la pointe de trois minutes sonne aussi.
	r.Pour = alertes.Duree(time.Minute)
	if x := b.c.essayerRegle(t.Context(), r, 7, fin); x.Fois != 15 {
		t.Errorf("une minute : %d fois", x.Fois)
	}
	// Temps dépassé : dit simplement.
	ctx, annuler := context.WithCancel(t.Context())
	annuler()
	if x := b.c.essayerRegle(ctx, r, 7, fin); x.Erreur != "essai trop long : règle trop lourde pour cette période" {
		t.Errorf("annulé : %+v", x)
	}
}
