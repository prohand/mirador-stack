// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/protocole"
)

// fileHeures : file d'attente des classements, comme celle de l'agent.
type fileHeures struct {
	mu sync.Mutex
	l  []protocole.TraficWebHeure
}

func (f *fileHeures) finies() []protocole.TraficWebHeure {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]protocole.TraficWebHeure(nil), f.l...)
}

// recues : retrait par identité (l'envoi lui-même), comme l'agent.
func (f *fileHeures) recues(envoyees []protocole.TraficWebHeure) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.l = slices.DeleteFunc(f.l, func(h protocole.TraficWebHeure) bool {
		return slices.ContainsFunc(envoyees, func(e protocole.TraficWebHeure) bool {
			return reflect.DeepEqual(e, h)
		})
	})
}

func TestEnvoyerHeuresWeb(t *testing.T) {
	var code atomic.Int32
	code.Store(http.StatusNoContent)
	var recues atomic.Int32
	var ancien atomic.Bool // serveur sans le chemin des classements
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ancien.Load() && r.URL.Path == protocole.CheminTraficWebHeure {
			recues.Add(1)
			http.NotFound(w, r)
			return
		}
		switch r.URL.Path {
		case protocole.CheminBattement:
			w.WriteHeader(http.StatusNoContent)
		case protocole.CheminTraficWebHeure:
			var h protocole.TraficWebHeure
			if err := json.NewDecoder(r.Body).Decode(&h); err != nil || h.Valider() != nil || r.Header.Get("Authorization") != "Bearer t" {
				http.Error(w, "illisible", http.StatusBadRequest)
				return
			}
			recues.Add(1)
			w.WriteHeader(int(code.Load()))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	f := &fileHeures{}
	heure := func(h int64) protocole.TraficWebHeure {
		return protocole.TraficWebHeure{Heure: h * 3600, Sites: []protocole.TraficWebHeureSite{{Site: "a.example.org", Requetes: 1,
			Codes: []protocole.DirectCompte{{Nom: "200", N: 1}}}}}
	}
	l := &Lien{Cfg: config.Agent{Serveur: srv.URL}, Token: "t", Client: srv.Client(), HeuresWeb: f.finies, HeuresWebRecues: f.recues,
		Journal: slog.New(slog.NewTextHandler(io.Discard, nil)), confirme: make(chan struct{})}
	ctx := context.Background()

	// Panne : gardées.
	f.l = []protocole.TraficWebHeure{heure(490_000), heure(490_001)}
	code.Store(http.StatusServiceUnavailable)
	if err := l.battre(ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.finies()) != 2 {
		t.Fatal("classements oubliés après un 503")
	}
	// Reçues : oubliées, dans l'ordre.
	code.Store(http.StatusNoContent)
	recues.Store(0)
	if err := l.battre(ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.finies()) != 0 || recues.Load() != 2 {
		t.Fatalf("après 204 : %d en file, %d reçues", len(f.finies()), recues.Load())
	}
	// Au plus 6 envois par battement.
	for i := range int64(9) {
		f.l = append(f.l, heure(490_010+i))
	}
	if err := l.battre(ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.finies()) != 3 {
		t.Fatalf("6 envois par battement : %d restent", len(f.finies()))
	}
	// Refusé (400) : oublié, la suite part.
	f.l = []protocole.TraficWebHeure{{Heure: 7}, heure(490_100)}
	recues.Store(0)
	if err := l.battre(ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.finies()) != 0 || recues.Load() != 1 {
		t.Fatalf("après 400 : %d en file, %d reçues", len(f.finies()), recues.Load())
	}
	// Serveur ancien (404) : file vidée, plus d'envoi.
	ancien.Store(true)
	f.l = []protocole.TraficWebHeure{heure(490_200), heure(490_201)}
	recues.Store(0)
	_ = l.battre(ctx)
	if len(f.finies()) != 0 || !l.sansHeuresWeb.Load() || recues.Load() != 1 {
		t.Fatalf("après 404 : %d en file, %d essais", len(f.finies()), recues.Load())
	}
	f.l = []protocole.TraficWebHeure{heure(490_300)}
	_ = l.battre(ctx)
	if recues.Load() != 1 || len(f.finies()) != 1 {
		t.Fatal("envoi après un 404")
	}
}
