// SPDX-License-Identifier: GPL-3.0-or-later

package paquets

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// TestMesureSuivi (MESURE_PAQUETS=1) : coût du suivi « En attente depuis »
// (SPEC § 233). Parc simulé : N machines × 50 paquets en attente, 7 jours
// d'historique (un point toutes les 30 min, toutes les 5 min la dernière
// heure). Mesure : premier rattrapage (20 machines par tour), tour
// ordinaire, lecture pour la page, taille de la base.
//
//	MESURE_PAQUETS=1 go test ./internal/server/paquets -run TestMesureSuivi -v
func TestMesureSuivi(t *testing.T) {
	if os.Getenv("MESURE_PAQUETS") == "" {
		t.Skip("MESURE_PAQUETS non défini")
	}
	for _, n := range []int{50, 300} {
		t.Run(fmt.Sprintf("%d machines", n), func(t *testing.T) { mesurer(t, n, 50) })
	}
}

func mesurer(t *testing.T, nbMachines, nbPaquets int) {
	ctx := context.Background()
	db := baseTest(t)
	m := nouvellesMetriques(t)
	t0 := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	machines := make([]string, nbMachines)
	app := m.db.Appender(ctx)
	for i := range machines {
		machines[i] = fmt.Sprintf("machine-%03d", i)
		for p := 0; p < nbPaquets; p++ {
			// Chaque paquet apparaît à un moment différent (0 à 7 jours).
			debut := t0.Add(-time.Duration((i*7+p*13)%168) * time.Hour)
			l := labels.FromStrings("__name__", "apt_upgrade_package", "instance", machines[i],
				"package", fmt.Sprintf("paquet-%02d", p), "from", "1.0-1", "to", "1.0-2", "security", fmt.Sprint(p%10/9))
			for ts := debut; !ts.After(t0); {
				if _, err := app.Append(0, l, ts.UnixMilli(), 1); err != nil {
					t.Fatal(err)
				}
				if t0.Sub(ts) > time.Hour {
					ts = ts.Add(30 * time.Minute)
				} else {
					ts = ts.Add(5 * time.Minute)
				}
			}
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	s := &Suivi{DB: db, Lecteur: m.lecteur(),
		Machines: func(context.Context) ([]string, error) { return machines, nil }}

	// mesure : durée et mémoire allouée d'une fonction.
	mesure := func(nom string, f func()) {
		var a, b runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&a)
		debut := time.Now()
		f()
		d := time.Since(debut)
		runtime.ReadMemStats(&b)
		t.Logf("%-38s %8.1f ms  %8.1f Mio alloués", nom, float64(d.Microseconds())/1000, float64(b.TotalAlloc-a.TotalAlloc)/(1<<20))
	}

	// Rattrapage : un tour toutes les 10 min jusqu'à ce que tout soit daté.
	tours := 0
	mesure("rattrapage complet (tous les tours)", func() {
		for ; tours < 100; tours++ {
			if err := s.Tour(ctx, t0); err != nil {
				t.Fatal(err)
			}
			var n int
			if err := db.QueryRow(`SELECT count(*) FROM paquets_suivis`).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n == nbMachines {
				tours++
				break
			}
		}
	})
	t.Logf("tours de rattrapage : %d", tours)
	mesure("tour ordinaire (rien de changé)", func() {
		if err := s.Tour(ctx, t0); err != nil {
			t.Fatal(err)
		}
	})
	mesure("Lire (toutes les machines, page)", func() {
		l, err := Lire(ctx, db, "")
		if err != nil || len(l) != nbMachines*nbPaquets {
			t.Fatalf("%d lignes, %v", len(l), err)
		}
	})
	mesure("PlusAncienneSecurite", func() {
		if _, _, err := PlusAncienneSecurite(ctx, db, machines); err != nil {
			t.Fatal(err)
		}
	})
	var pages, taille int64
	if err := db.QueryRow(`SELECT page_count, page_size FROM pragma_page_count, pragma_page_size`).Scan(&pages, &taille); err != nil {
		t.Fatal(err)
	}
	var octets int64
	if err := db.QueryRow(`SELECT coalesce(sum(pgsize), 0) FROM dbstat WHERE name LIKE 'paquets_%' OR name LIKE 'sqlite_autoindex_paquets_%'`).Scan(&octets); err != nil {
		t.Logf("dbstat indisponible (%v) ; base entière : %d Kio", err, pages*taille/1024)
	} else {
		t.Logf("tables paquets_* : %d Kio (%d lignes)", octets/1024, nbMachines*nbPaquets)
	}
}
