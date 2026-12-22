// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Une adresse notée ne garde pas en mémoire la ligne de journal d'où elle
// vient (revue du 22/12, SPEC § 285).
func TestNoter4xxNeGardePasLaLigne(t *testing.T) {
	c, _ := classementsTest(time.Unix(1_765_000_800, 0))
	tas := func() uint64 {
		var m runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	avant := tas()
	reste := strings.Repeat("a", 16<<10)
	for i := range 2000 {
		ligne := fmt.Sprintf("10.0.%d.%d %s", i/250, i%250, reste)
		c.Noter4xx(ligne[:strings.IndexByte(ligne, ' ')])
	}
	apres := tas()
	if apres > avant && apres-avant > 4<<20 { // 32 Mio avec les lignes
		t.Errorf("%d Kio gardés pour 2000 adresses", (apres-avant)>>10)
	}
	runtime.KeepAlive(c)
}
