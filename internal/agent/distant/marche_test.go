// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/gardien"
	"mirador-stack/internal/marche"
	"mirador-stack/internal/protocole"
)

// Erreurs de l'agent (SPEC § 558 et 559) : l'arrêt imprévu et la tâche
// relancée partent après un battement ; panne : gardés ; serveur ancien :
// plus d'envoi ; la pause d'un plantage en boucle prévient avant d'attendre.
func TestMarche(t *testing.T) {
	var code, demandes atomic.Int32
	code.Store(http.StatusServiceUnavailable)
	var recus []protocole.Incident
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != protocole.CheminMarche {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var m protocole.Marche
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil || len(m.Incidents) == 0 {
			t.Errorf("corps : %v", err)
		}
		for _, i := range m.Incidents {
			if err := i.Valider(time.Now()); err != nil {
				t.Errorf("%+v : %v", i, err)
			}
		}
		demandes.Add(1)
		recus = m.Incidents
		w.WriteHeader(int(code.Load()))
	}))
	defer srv.Close()
	muet := slog.New(slog.NewTextHandler(io.Discard, nil))
	d := t.TempDir()
	if _, _, err := marche.OuvrirAgent(d, "0.55.2", time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	m := OuvrirMarche(d, muet) // arrêté net entre les deux
	l := &Lien{Cfg: config.Agent{Serveur: srv.URL}, Token: "t", Client: srv.Client(), Marche: m, Journal: muet, confirme: make(chan struct{})}
	ctx := context.Background()
	_ = l.battre(ctx)
	if demandes.Load() != 1 || len(m.attente) != 1 {
		t.Fatalf("panne : %d envois, %d gardés", demandes.Load(), len(m.attente))
	}
	code.Store(http.StatusNoContent)
	_ = l.battre(ctx)
	if len(recus) != 1 || recus[0].Cause != protocole.IncidentInconnu || len(m.attente) != 0 {
		t.Fatalf("reçus : %+v ; restent %d", recus, len(m.attente))
	}
	_ = l.battre(ctx) // rien à dire : pas de requête
	if demandes.Load() != 2 {
		t.Error("requête sans rien à dire")
	}
	// Tâche en erreur, au nom de travers.
	func() {
		defer gardien.Rattraper("SNMP : switch\n\x00" + strings.Repeat("é", 300))
		var vide []int
		_ = vide[len(d)]
	}()
	for i := 0; i < 100; i++ { // prévenu à part
		m.mu.Lock()
		n := len(m.attente)
		m.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = l.battre(ctx)
	if len(recus) != 1 || recus[0].Cause != protocole.IncidentTache || !strings.HasPrefix(recus[0].Tache, "SNMP : switch") || !strings.Contains(recus[0].Detail, "index out of range") {
		t.Fatalf("tâche : %+v", recus)
	}
	// Redit au démarrage suivant (la réponse a pu se perdre), envoyé avant la
	// pause ; un arrêt demandé coupe l'attente.
	m.Arreter()
	m2 := OuvrirMarche(d, muet)
	l.Marche = nil
	court, annuler := context.WithTimeout(ctx, 300*time.Millisecond)
	defer annuler()
	avant := demandes.Load()
	if m2.patienter(court, l, false, time.Hour) || demandes.Load() != avant+1 || recus[0].Cause != protocole.IncidentInconnu {
		t.Errorf("pause : %d envois, %+v", demandes.Load()-avant, recus)
	}
	if !m2.patienter(ctx, l, true, time.Hour) || !m2.patienter(ctx, l, false, time.Millisecond) || !m2.Patienter(ctx, l, false) {
		t.Error("attente de trop")
	}
	// Serveur d'avant le § 559.
	m2.noter(protocole.Incident{Cause: protocole.IncidentTache, Le: time.Now().Unix(), Tache: "x"})
	code.Store(http.StatusNotFound)
	_ = l.battre(ctx)
	avant = demandes.Load()
	m2.noter(protocole.Incident{Cause: protocole.IncidentTache, Le: time.Now().Unix(), Tache: "y"})
	_ = l.battre(ctx)
	if demandes.Load() != avant {
		t.Error("insiste auprès d'un vieux serveur")
	}
	// Bornes.
	for range 3 * protocole.MaxIncidents {
		m2.noter(protocole.Incident{Cause: protocole.IncidentTache, Tache: "z"})
	}
	if len(m2.attente) != protocole.MaxIncidents {
		t.Errorf("%d en attente", len(m2.attente))
	}
}
