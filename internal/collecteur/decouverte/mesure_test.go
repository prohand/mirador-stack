// SPDX-License-Identifier: GPL-3.0-or-later

package decouverte

import (
	"context"
	"net/netip"
	"os"
	"runtime"
	"testing"
	"time"
)

// Mesure (MESURE=1) : passage sur 64 adresses de la boucle locale (ports
// fermés : réponse immédiate), durée et mémoire.
func TestMesurePassage(t *testing.T) {
	if os.Getenv("MESURE") == "" {
		t.Skip("MESURE=1 pour mesurer")
	}
	var as []netip.Addr
	for i := 1; i <= 64; i++ {
		as = append(as, netip.AddrFrom4([4]byte{127, 0, 1, byte(i)}))
	}
	var avant, apres runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&avant)
	debut := time.Now()
	r := Passer(context.Background(), as)
	runtime.ReadMemStats(&apres)
	t.Logf("%d adresses, %d ports ouverts, %s, %d Kio alloués, %d allocations", len(as), len(r), time.Since(debut).Round(time.Millisecond),
		(apres.TotalAlloc-avant.TotalAlloc)/1024, apres.Mallocs-avant.Mallocs)
}
