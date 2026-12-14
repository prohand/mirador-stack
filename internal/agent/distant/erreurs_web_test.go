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
	"mirador-stack/internal/protocole"
)

// Erreurs 5xx (SPEC § 219.17) : question au serveur (envoi vide), toutes
// les 10 min tant que le réglage est coupé ; lignes envoyées après chaque
// battement quand il est coché ; serveur ancien : plus rien.
func TestEnvoyerErreursWeb(t *testing.T) {
	var garder atomic.Bool // réglage du serveur
	var ancien atomic.Bool // serveur sans le chemin
	var appels, lignes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == protocole.CheminBattement:
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == protocole.CheminTraficWebErreurs && !ancien.Load():
			var e protocole.TraficWebErreurs
			if err := json.NewDecoder(r.Body).Decode(&e); err != nil || e.Valider() != nil {
				http.Error(w, "illisible", http.StatusBadRequest)
				return
			}
			appels.Add(1)
			lignes.Add(int32(len(e.Lignes)))
			h := "0"
			if garder.Load() {
				h = "1"
			}
			w.Header().Set(protocole.EnteteWebErreurs, h)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	var lecteur atomic.Bool // ce que le lecteur a reçu
	enAttente := 0
	l := &Lien{Cfg: config.Agent{Serveur: srv.URL}, Token: "t", Client: srv.Client(),
		ErreursWeb: func() protocole.TraficWebErreurs {
			var e protocole.TraficWebErreurs
			for range enAttente {
				e.Lignes = append(e.Lignes, protocole.DirectLigne{T: time.Now().UnixMilli(), Site: "a", Code: 502, Duree: -1, Octets: -1})
			}
			enAttente = 0
			return e
		},
		GarderErreursWeb: lecteur.Store,
		Journal:          slog.New(slog.NewTextHandler(io.Discard, nil)), confirme: make(chan struct{})}
	ctx := context.Background()
	battre := func() {
		t.Helper()
		if err := l.battre(ctx); err != nil {
			t.Fatal(err)
		}
	}
	// Réglage coupé : une question, puis rien pendant 10 min.
	battre()
	battre()
	if appels.Load() != 1 || lecteur.Load() {
		t.Fatalf("coupé : %d appels, lecteur %v", appels.Load(), lecteur.Load())
	}
	// 10 min plus tard : nouvelle question ; le réglage est coché.
	garder.Store(true)
	l.questionErreurs.Store(time.Now().Unix() - 1)
	battre()
	if appels.Load() != 2 || !lecteur.Load() {
		t.Fatalf("coché : %d appels, lecteur %v", appels.Load(), lecteur.Load())
	}
	// Lignes en attente : envoyées au battement suivant ; rien en attente : rien.
	enAttente = 3
	battre()
	battre()
	if appels.Load() != 3 || lignes.Load() != 3 {
		t.Fatalf("envoi : %d appels, %d lignes", appels.Load(), lignes.Load())
	}
	// Décoché (réponse « 0 ») : le lecteur ne garde plus rien.
	garder.Store(false)
	enAttente = 1
	battre()
	if lecteur.Load() || l.erreursWeb.Load() {
		t.Fatal("toujours gardées après « 0 »")
	}
	// Serveur ancien (404) : plus aucun envoi.
	ancien.Store(true)
	l.questionErreurs.Store(0)
	battre()
	n := appels.Load()
	l.questionErreurs.Store(0)
	battre()
	if !l.sansErreursWeb.Load() || appels.Load() != n {
		t.Fatalf("serveur ancien : %v, %d appels", l.sansErreursWeb.Load(), appels.Load())
	}
}
