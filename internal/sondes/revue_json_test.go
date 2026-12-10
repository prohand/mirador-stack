// SPDX-License-Identifier: GPL-3.0-or-later

package sondes

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
)

// SPEC § 181 (revue du 10/12) : réponse JSON décodée en entier pour lire
// un champ. Mesuré le 10/12 avant correction : 1 Mio de « [0,0,…] »
// allouait 62 Mio ; après : refusée au-delà de 64 Kio, 0,2 Mio alloués.
func TestChampJSONGrandeReponse(t *testing.T) {
	corps := append([]byte(`{"status":"ok","bourrage":[`), bytes.Repeat([]byte("0,"), 500_000)...)
	corps = append(corps, `0]}`...)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(corps) }))
	defer srv.Close()
	s := Sonde{Nom: "api", Type: HTTP, Cible: srv.URL, ChampJSON: "status", ValeurJSON: "ok"}
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	r := Essayer(context.Background(), s, Options{})
	runtime.ReadMemStats(&m1)
	alloue := m1.TotalAlloc - m0.TotalAlloc
	t.Logf("réponse de %.1f Mio : %.2f Mio alloués", float64(len(corps))/(1<<20), float64(alloue)/(1<<20))
	if r.OK || !strings.Contains(r.Erreur, "trop grande") {
		t.Errorf("grande réponse JSON : %+v", r)
	}
	if alloue > 4<<20 {
		t.Errorf("%.1f Mio alloués", float64(alloue)/(1<<20))
	}
	// Petite réponse : toujours lue.
	petit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"status":"ok"}`)) }))
	defer petit.Close()
	s.Cible = petit.URL
	if r := Essayer(context.Background(), s, Options{}); !r.OK {
		t.Errorf("petite réponse : %+v", r)
	}
	// Contenu et champ JSON : le contenu est cherché dans 1 Mio, le champ
	// JSON refusé au-delà de 64 Kio.
	s.Cible, s.Contenu = srv.URL, "bourrage"
	if r := Essayer(context.Background(), s, Options{}); r.OK || !strings.Contains(r.Erreur, "trop grande") {
		t.Errorf("contenu et champ JSON : %+v", r)
	}
}
