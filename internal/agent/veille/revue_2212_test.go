// SPDX-License-Identifier: GPL-3.0-or-later

package veille

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"
)

// Relais arrêté quelques secondes : les essais ratés ne font pas avancer
// l'heure de reprise (revue du 22/12, SPEC § 285).
func TestRepriseDepuisLaCoupure(t *testing.T) {
	ancien := repriseDocker
	repriseDocker = 300 * time.Millisecond
	t.Cleanup(func() { repriseDocker = ancien })
	var mu sync.Mutex
	var depuis []int64
	assez := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		n, _ := strconv.ParseInt(req.URL.Query().Get("since"), 10, 64)
		depuis = append(depuis, n)
		if len(depuis) == 4 {
			close(assez)
		}
		if len(depuis) > 1 {
			http.Error(w, "relais en panne", http.StatusBadGateway)
		}
	}))
	defer srv.Close()
	v := &Veilleur{Signaler: (&recueil{}).noter, Docker: srv.URL, Journal: slog.New(slog.DiscardHandler)}
	ctx, arreter := context.WithTimeout(context.Background(), 20*time.Second)
	defer arreter()
	go v.ecouterDocker(ctx)
	select {
	case <-assez:
	case <-ctx.Done():
		t.Fatal("4 essais attendus")
	}
	mu.Lock()
	defer mu.Unlock()
	if depuis[1] == 0 || depuis[2] != depuis[1] || depuis[3] != depuis[1] {
		t.Errorf("heures de reprise : %v", depuis)
	}
}
