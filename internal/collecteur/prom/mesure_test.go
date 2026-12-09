// SPDX-License-Identifier: GPL-3.0-or-later

package prom

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/agent/remotewrite"
)

// TestMesure (MIRADOR_MESURE=1) : pire cas du SPEC § 178, 20 exporteurs de
// 2 000 séries lus ensemble, lots encodés comme par le collecteur. Donne
// le tas après lecture et le temps CPU d'un tour.
func TestMesure(t *testing.T) {
	if os.Getenv("MIRADOR_MESURE") == "" {
		t.Skip("MIRADOR_MESURE=1 pour mesurer")
	}
	var sb strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&sb, "node_s%d{device=\"sd%d\",mode=\"idle\",cpu=\"%d\"} %d.5\n", i%60, i, i%8, i)
	}
	page := sb.String()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(page)) }))
	defer srv.Close()
	var mu sync.Mutex
	var enc remotewrite.Encoder
	var octets atomic.Int64
	var lots atomic.Int32
	envoyer := func(b *metrics.Batch) {
		mu.Lock()
		octets.Add(int64(len(enc.Encode(nil, b))))
		mu.Unlock()
		lots.Add(1)
	}
	runtime.GC()
	var m0 runtime.MemStats
	runtime.ReadMemStats(&m0)
	ctx, fin := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	debut := time.Now()
	for i := range config.MaxExporteurs {
		e := config.Exporteur{Machine: fmt.Sprintf("eq%d", i), Nom: "node", Adresse: srv.URL, Intervalle: config.Duree(time.Hour)}
		wg.Add(1)
		go func() { defer wg.Done(); Tourner(ctx, e, envoyer, nil) }()
	}
	for lots.Load() < int32(config.MaxExporteurs) {
		time.Sleep(10 * time.Millisecond)
	}
	duree := time.Since(debut)
	var m1, m2 runtime.MemStats
	runtime.ReadMemStats(&m1)
	runtime.GC()
	runtime.ReadMemStats(&m2) // gardé entre deux tours (après ramasse-miettes)
	fin()
	wg.Wait()
	t.Logf("20 × 2000 séries lus ensemble : tour en %v, tas au pic %.1f Mio, gardé entre deux tours %.1f Mio (avant %.1f), alloué %.1f Mio, remote write %.0f Kio",
		duree, float64(m1.HeapInuse)/(1<<20), float64(m2.HeapInuse)/(1<<20), float64(m0.HeapInuse)/(1<<20),
		float64(m1.TotalAlloc-m0.TotalAlloc)/(1<<20), float64(octets.Load())/1024)
}
