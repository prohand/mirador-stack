// SPDX-License-Identifier: GPL-3.0-or-later

package bmc

import (
	"context"
	"os"
	"runtime"
	"testing"
	"time"
)

// Mesure (MESURE=1) : durée et mémoire d'une lecture Redfish complète
// (7 requêtes HTTPS, connexion gardée entre deux lectures).
func TestMesureRedfish(t *testing.T) {
	if os.Getenv("MESURE") == "" {
		t.Skip("MESURE=1 pour mesurer")
	}
	_, cfg := carteTest(t, "secret", nil)
	l := NouveauRedfish(cfg)
	defer l.Fermer()
	if _, err := l.Lire(context.Background()); err != nil {
		t.Fatal(err)
	}
	const n = 50
	var avant, apres runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&avant)
	debut := time.Now()
	for i := 0; i < n; i++ {
		if _, err := l.Lire(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	d := time.Since(debut) / n
	runtime.ReadMemStats(&apres)
	t.Logf("lecture Redfish : %v, %d Kio alloués (serveur de test compris)", d, (apres.TotalAlloc-avant.TotalAlloc)/n/1024)
}
