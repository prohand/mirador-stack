// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
)

// SPEC § 183 : à l'arrêt du serveur (contexte de base annulé, web.go), une
// demande de configuration gardée ouverte recevait « 200 » sans corps
// (l'agent journalisait « configuration distante illisible : EOF »). Elle
// reçoit maintenant une erreur franche : 503, réessayer dans 5 s.
func TestConfigArretServeur(t *testing.T) {
	b := nouveauBanc(t)
	token, _ := TokenManuel(ctx, b.db, "pc", "admin", t0)
	w := b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "")
	if w.Code != http.StatusOK {
		t.Fatal(w.Code)
	}
	etag := w.Header().Get("ETag")
	base, arreter := context.WithCancel(context.Background())
	r := httptest.NewRequestWithContext(base, http.MethodGet, protocole.CheminConfig, nil)
	r.RemoteAddr = net.JoinHostPort("192.0.2.10", "5000")
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("If-None-Match", etag)
	r.Header.Set(protocole.EnteteAttendre, "30")
	go func() {
		time.Sleep(200 * time.Millisecond)
		arreter() // arrêt du serveur pendant l'attente
	}()
	w = httptest.NewRecorder()
	b.h.ServeHTTP(w, r)
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != "5" {
		t.Fatalf("arrêt pendant l'attente : HTTP %d, Retry-After %q, corps %q", w.Code, w.Header().Get("Retry-After"), w.Body)
	}
}
