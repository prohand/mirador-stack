// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/envoi"
)

// A6 : le battement note les refus du token (401) dans le suivi commun ;
// après 1 h de refus, il ne part plus qu'une fois toutes les 5 min.
func TestRevue2911BattementTokenRefuse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	var mu sync.Mutex
	h := time.Now()
	r := &envoi.Refus{Journal: slog.New(slog.DiscardHandler), Horloge: func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return h
	}}
	cfg := config.Defaut()
	cfg.Serveur = srv.URL
	l := &Lien{Cfg: cfg, Locale: cfg, Token: "x", Client: srv.Client(), Journal: slog.New(slog.DiscardHandler), Refus: r}
	l.ReglerRythmes(time.Minute, 5*time.Minute, time.Hour, time.Hour, time.Nanosecond)
	if err := l.battre(context.Background()); err == nil {
		t.Fatal("battement refusé vu comme réussi")
	}
	if d := l.prochainBattement(); d > 2*time.Minute {
		t.Fatalf("avant 1 h de refus : %v (rythme normal attendu)", d)
	}
	mu.Lock()
	h = h.Add(61 * time.Minute)
	mu.Unlock()
	_ = l.battre(context.Background())
	if !r.Actif() {
		t.Fatal("refus non noté par le battement")
	}
	for i := 0; i < 20; i++ {
		if d := l.prochainBattement(); d < 4*time.Minute {
			t.Fatalf("token refusé depuis 1 h : battement dans %v (5 min attendues)", d)
		}
	}
}
