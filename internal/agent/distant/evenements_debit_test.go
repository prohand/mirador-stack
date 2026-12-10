// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/protocole"
)

// SPEC § 181 (revue du 10/12) : une rafale d'événements (signaux D-Bus,
// lignes de journal) ne fait pas une requête par événement.
func TestSignalerDebitBorne(t *testing.T) {
	var recus atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == protocole.CheminEvenement {
			recus.Add(1)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	l := &Lien{Cfg: config.Agent{Serveur: srv.URL}, Token: "t", Client: srv.Client(), Journal: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for range 1000 {
		l.Signaler(context.Background(), protocole.EvenementAgent{Type: protocole.EvenementService, Objet: "x.service", Texte: "passé en échec"})
	}
	limite := time.Now().Add(5 * time.Second)
	for recus.Load() < rafaleEvenements && time.Now().Before(limite) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	if n := recus.Load(); n != rafaleEvenements {
		t.Errorf("%d requêtes pour 1000 événements, attendu %d", n, rafaleEvenements)
	}
}

// Seau : rafale de 20, puis un toutes les 3 s ; les refus sont comptés et
// rendus une fois, avec l'événement accepté suivant.
func TestSeauEvenements(t *testing.T) {
	var s seauEvenements
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	for i := range rafaleEvenements {
		if ok, _ := s.prendre(t0); !ok {
			t.Fatalf("événement %d refusé dans la rafale", i)
		}
	}
	for range 5 {
		if ok, _ := s.prendre(t0.Add(time.Second)); ok {
			t.Fatal("au-delà de la rafale : accepté")
		}
	}
	ok, jetes := s.prendre(t0.Add(intervalleEvenement))
	if !ok || jetes != 5 {
		t.Errorf("après 3 s : %v, %d refusés (attendu 5)", ok, jetes)
	}
	if ok, _ := s.prendre(t0.Add(intervalleEvenement)); ok {
		t.Error("deux événements pour un seul intervalle")
	}
	// Longue pause : le seau se remplit, jamais au-delà de la rafale.
	n := 0
	for {
		if ok, _ := s.prendre(t0.Add(time.Hour)); !ok {
			break
		}
		n++
	}
	if n != rafaleEvenements {
		t.Errorf("après une heure : %d acceptés, attendu %d", n, rafaleEvenements)
	}
}
