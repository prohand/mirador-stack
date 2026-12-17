// SPDX-License-Identifier: GPL-3.0-or-later

package envoi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// Revue du 16/12, SPEC § 230 : le client par défaut ne suit pas les
// redirections. Une 307 renvoie le corps et, vers le même hôte, l'en-tête
// Authorization : le token ne doit jamais partir vers une autre adresse.
func TestEnvoiSansRedirection(t *testing.T) {
	var ailleurs atomic.Int32
	autre := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ailleurs.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
	}))
	defer autre.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, autre.URL+"/vol", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	e := NewExpediteur(NewFile(4), Options{URL: srv.URL + "/api/v1/write", Token: "token-de-test"})
	err := e.envoyer(context.Background(), []byte("lot"))
	var eh *ErreurHTTP
	if err == nil || !errors.As(err, &eh) || eh.Code != http.StatusTemporaryRedirect {
		t.Errorf("redirection : erreur %v, attendu HTTP 307", err)
	}
	if n := ailleurs.Load(); n != 0 {
		t.Errorf("%d requête(s) suivie(s) vers l'autre adresse", n)
	}
}
