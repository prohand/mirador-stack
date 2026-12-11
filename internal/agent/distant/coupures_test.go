// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/envoi"
	"mirador-stack/internal/protocole"
)

// Coupures (SPEC § 195) : envoyées après un battement réussi, puis
// oubliées ; serveur ancien (404) : plus d'envoi ; panne : gardées.
func TestEnvoyerCoupures(t *testing.T) {
	var code atomic.Int32
	code.Store(http.StatusNoContent)
	var recues atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case protocole.CheminBattement:
			w.WriteHeader(http.StatusNoContent)
		case protocole.CheminCoupures:
			var c protocole.Coupures
			if err := json.NewDecoder(r.Body).Decode(&c); err != nil || len(c.Coupures) == 0 || r.Header.Get("Authorization") != "Bearer t" {
				http.Error(w, "illisible", http.StatusBadRequest)
				return
			}
			recues.Add(int32(len(c.Coupures))) // #nosec G115 -- test
			w.WriteHeader(int(code.Load()))
		}
	}))
	defer srv.Close()
	t0 := time.Now()
	maintenant := t0
	suivi := &envoi.Coupures{Horloge: func() time.Time { return maintenant }}
	couper := func() {
		suivi.Noter(context.DeadlineExceeded)
		maintenant = maintenant.Add(5 * time.Minute)
		suivi.Noter(nil)
	}
	l := &Lien{Cfg: config.Agent{Serveur: srv.URL}, Token: "t", Client: srv.Client(), Coupures: suivi,
		Journal: slog.New(slog.NewTextHandler(io.Discard, nil)), confirme: make(chan struct{})}
	ctx := context.Background()

	// Panne du serveur : gardées pour le battement suivant.
	couper()
	code.Store(http.StatusServiceUnavailable)
	if err := l.battre(ctx); err != nil {
		t.Fatal(err)
	}
	if len(suivi.Finies()) != 1 {
		t.Fatal("coupure oubliée après un refus 503")
	}
	// Reçues : oubliées.
	code.Store(http.StatusNoContent)
	_ = l.battre(ctx)
	if len(suivi.Finies()) != 0 || recues.Load() != 2 {
		t.Fatalf("après 204 : %d gardées, %d reçues", len(suivi.Finies()), recues.Load())
	}
	// Rien à envoyer : pas de requête.
	_ = l.battre(ctx)
	if recues.Load() != 2 {
		t.Error("requête sans coupure")
	}
	// Serveur d'avant le § 195 : plus rien ensuite.
	couper()
	code.Store(http.StatusNotFound)
	_ = l.battre(ctx)
	couper()
	_ = l.battre(ctx)
	if recues.Load() != 3 || !l.sansCoupures.Load() {
		t.Errorf("après 404 : %d reçues", recues.Load())
	}
}
