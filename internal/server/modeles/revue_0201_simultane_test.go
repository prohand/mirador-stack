// SPDX-License-Identifier: GPL-3.0-or-later

package modeles

import (
	"context"
	"sync"
	"testing"
)

// Plusieurs seuils du même modèle réglés au même moment : tous gardés.
func TestSeuilsReglesEnMemeTemps(t *testing.T) {
	ctx, db := context.Background(), basePerso(t)
	seuils := map[string]float64{"cpu_pct": 81, "disque_libre_pct": 12, "memoire_libre_pct": 7, "inodes_libres_pct": 6, "io_disque_pct": 91}
	for range 20 {
		if _, err := db.Exec(`DELETE FROM modeles_attribues`); err != nil {
			t.Fatal(err)
		}
		var g sync.WaitGroup
		for p, v := range seuils {
			g.Go(func() {
				if err := ReglerSeuil(ctx, db, PorteeParc, "linux", p, &v, "test", t0); err != nil {
					t.Error(err)
				}
			})
		}
		g.Wait()
		as, err := Lister(ctx, db, PorteeParc)
		if err != nil || len(as) != 1 || len(as[0].Parametres) != len(seuils) {
			t.Fatalf("seuil perdu : %+v %v", as, err)
		}
	}
}
