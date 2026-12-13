// SPDX-License-Identifier: GPL-3.0-or-later

package vsphere

import (
	"context"
	"os"
	"runtime"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
)

// Mesure (SPEC § 214.8) : durée et mémoire d'une lecture contre le
// simulateur vcsim de VMware (outil de test, jamais livré), lancée à la
// main : VCSIM=https://127.0.0.1:18989 U=utilisateur P=mot-de-passe.
func TestMesureVcsim(t *testing.T) {
	u := os.Getenv("VCSIM")
	if u == "" {
		t.Skip("mesure : VCSIM=https://adresse-du-simulateur U=… P=…")
	}
	controleLAN = nil
	c := nouveauClient(config.VSphere{Machine: "x", Adresse: u, Utilisateur: os.Getenv("U"), MotDePasse: os.Getenv("P")})
	r, err := c.Lire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	const n = 20
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	debut := time.Now()
	for i := 0; i < n; i++ {
		if r, err = c.Lire(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	d := time.Since(debut) / n
	runtime.ReadMemStats(&b)
	bt := metrics.NewBatch(256, nil)
	r.Ajouter(bt)
	t.Logf("%d VM : %v par lecture (simulateur compris), %.2f Mio alloués par lecture, %d séries", len(r.VMs), d, float64(b.TotalAlloc-a.TotalAlloc)/n/(1<<20), bt.Len())
}
