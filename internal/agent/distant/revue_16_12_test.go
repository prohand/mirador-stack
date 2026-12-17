// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"mirador-stack/internal/protocole"
)

// Revue du 16/12, SPEC § 230 : le client des échanges avec le serveur ne
// suit pas les redirections. Une 307 renverrait le corps (jeton
// d'enrôlement) vers une autre adresse.
func TestEnrolementSansRedirection(t *testing.T) {
	var ailleurs atomic.Int32
	autre := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ailleurs.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = w.Write([]byte(`{"statut":"en_attente"}`))
	}))
	defer autre.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, autre.URL+"/vol", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	e := &Enrolement{URL: srv.URL + "/api/agent/v1/enroll", Jeton: "jeton-de-test", Client: NouveauClient()}
	if _, err := e.demander(context.Background(), protocole.DemandeEnrolement{Jeton: e.Jeton}); err == nil {
		t.Error("redirection acceptée")
	}
	if n := ailleurs.Load(); n != 0 {
		t.Errorf("jeton envoyé %d fois vers l'autre adresse", n)
	}
	if NouveauClient().CheckRedirect == nil {
		t.Error("NouveauClient suit les redirections")
	}
}
