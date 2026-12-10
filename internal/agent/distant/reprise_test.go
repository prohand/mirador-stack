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

// SPEC § 183 (retour du 10/12 : « la vue en direct ne marche plus » après
// la mise à jour du serveur). À l'arrêt du serveur, la demande de
// configuration gardée ouverte est coupée (réponse vide, 503, 502 du
// proxy…). L'agent attendait alors son rythme habituel (5 min) avant de
// redemander : pendant ce temps, aucune page ne pouvait lancer le direct.
// Il doit redemander vite, et le direct démarrer dès que le serveur est
// revenu.
func TestRepriseApresArretServeur(t *testing.T) {
	avant := repriseConfig
	repriseConfig = 50 * time.Millisecond
	defer func() { repriseConfig = avant }()

	var demandes, releves atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		switch r.URL.Path {
		case protocole.CheminConfig:
			n := demandes.Add(1)
			w.Header().Set(protocole.EnteteAttente, "1") // serveur qui garde la demande ouverte
			switch {
			case n == 1:
				w.WriteHeader(http.StatusNotModified)
			case n == 2:
				// Arrêt du serveur 0.7.5 et d'avant : « 200 » sans corps.
				w.Header().Del(protocole.EnteteAttente)
				w.WriteHeader(http.StatusOK)
			case n == 3:
				// Serveur encore arrêté (proxy devant) : 502.
				w.Header().Del(protocole.EnteteAttente)
				w.WriteHeader(http.StatusBadGateway)
			default:
				// Serveur revenu, une page regarde la machine.
				w.Header().Set(protocole.EnteteDirect, "30")
				w.WriteHeader(http.StatusNotModified)
			}
		case protocole.CheminDirect:
			releves.Add(1)
			w.Header().Set(protocole.EnteteDirect, "0")
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()
	l := &Lien{Cfg: config.Agent{Serveur: srv.URL}, Token: "t", Client: srv.Client(), Journal: slog.New(slog.DiscardHandler),
		releveDirect: func(time.Time) protocole.Direct { return protocole.Direct{CPU: 1} },
		releveReseau: func(time.Time) protocole.Direct { return protocole.Direct{} }}
	// Rythme habituel d'une heure : seul le nouvel essai rapide peut
	// redemander dans le temps du test.
	l.ReglerRythmes(time.Hour, time.Hour, time.Hour, time.Hour, time.Nanosecond)
	l.attenteConfig = AttenteConfig
	ctx, fin := context.WithTimeout(context.Background(), 5*time.Second)
	defer fin()
	go l.boucleConfig(ctx)
	for releves.Load() == 0 && ctx.Err() == nil {
		time.Sleep(10 * time.Millisecond)
	}
	if releves.Load() == 0 {
		t.Fatalf("pas de direct après le retour du serveur (%d demandes de configuration)", demandes.Load())
	}
}

// Les nouveaux essais s'espacent (5 s, 10 s, 20 s…) sans dépasser le rythme
// habituel, et seulement pour un serveur qui gardait la demande ouverte.
func TestRepriseEspacee(t *testing.T) {
	avant := repriseConfig
	repriseConfig = 20 * time.Millisecond
	defer func() { repriseConfig = avant }()

	var demandes atomic.Int32
	var gardee atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != protocole.CheminConfig {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if demandes.Add(1) == 1 {
			if gardee.Load() {
				w.Header().Set(protocole.EnteteAttente, "1")
			}
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable) // serveur toujours absent
	}))
	defer srv.Close()
	compter := func(attente bool) int32 {
		demandes.Store(0)
		gardee.Store(attente)
		l := &Lien{Cfg: config.Agent{Serveur: srv.URL}, Token: "t", Client: srv.Client(), Journal: slog.New(slog.DiscardHandler)}
		l.ReglerRythmes(time.Hour, time.Second, time.Hour, time.Hour, time.Nanosecond)
		l.attenteConfig = AttenteConfig
		ctx, fin := context.WithTimeout(context.Background(), 3500*time.Millisecond)
		defer fin()
		l.boucleConfig(ctx)
		return demandes.Load()
	}
	// Serveur qui garde la demande ouverte : 1 réussie, la suivante 2 s
	// après (une toutes les 2 s au plus), en erreur, puis essais espacés de
	// ~20, 40, 80, 160, 320, 640 ms, puis 1 s (rythme habituel ici) : 6 à
	// 10 demandes en 3,5 s (étalement ± 20 %), jamais une rafale.
	if n := compter(true); n < 6 || n > 10 {
		t.Errorf("serveur qui gardait la demande : %d demandes en 3,5 s (attendu 6 à 10)", n)
	}
	// Ancien serveur (pas de demande gardée) : rythme habituel (1 s ici).
	if n := compter(false); n > 5 {
		t.Errorf("ancien serveur : %d demandes en 3,5 s (rythme habituel attendu)", n)
	}
}
