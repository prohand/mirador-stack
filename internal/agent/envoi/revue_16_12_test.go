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
	"time"

	"mirador-stack/internal/protocole"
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

// Revue du 16/12, SPEC § 230.3 : acquittement par identité. File pleine
// (MaxCoupures) ; une coupure finit pendant l'envoi et pousse la plus
// vieille dehors : après l'accusé de réception, la nouvelle reste.
func TestCoupuresRecuesParIdentite(t *testing.T) {
	h := &horlogeTest{t: time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC)}
	c := &Coupures{Horloge: h.maintenant}
	coupure := func() {
		c.Noter(context.DeadlineExceeded)
		h.avancer(2 * time.Minute)
		c.Noter(nil)
		h.avancer(time.Minute)
	}
	for range protocole.MaxCoupures {
		coupure()
	}
	envoyees := c.Finies()
	coupure() // pendant l'envoi
	c.Recues(envoyees)
	reste := c.Finies()
	if len(reste) != 1 || reste[0].Debut <= envoyees[len(envoyees)-1].Debut {
		t.Fatalf("après l'accusé : %+v (attendu la seule coupure nouvelle)", reste)
	}
}
