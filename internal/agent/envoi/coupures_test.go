// SPDX-License-Identifier: GPL-3.0-or-later

package envoi

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
)

// Coupure : début au premier échec, fin au premier succès, causes dans
// l'ordre (3 au plus, sans doublon), dernier code HTTP gardé.
func TestCoupures(t *testing.T) {
	h := &horlogeTest{t: time.Date(2026, 12, 11, 14, 2, 0, 0, time.UTC)}
	c := &Coupures{Horloge: h.maintenant}
	c.Noter(nil) // succès sans coupure : rien
	c.Noter(context.DeadlineExceeded)
	h.avancer(5 * time.Minute)
	c.Noter(&ErreurHTTP{Code: 502, Texte: "<html>Bad Gateway</html>"})
	c.Noter(context.DeadlineExceeded) // cause déjà vue
	c.Noter(&net.DNSError{Err: "no such host"})
	c.Noter(fmt.Errorf("x : %w", syscall.ECONNREFUSED)) // 4e cause : pas gardée
	if f := c.Finies(); f != nil {
		t.Fatalf("coupure finie trop tôt : %+v", f)
	}
	h.avancer(28 * time.Minute)
	c.Noter(nil)
	f := c.Finies()
	if len(f) != 1 {
		t.Fatalf("coupures : %+v", f)
	}
	e := f[0]
	want := []string{protocole.CauseDelai, protocole.CausePasserelle, protocole.CauseDNS}
	if e.Debut != time.Date(2026, 12, 11, 14, 2, 0, 0, time.UTC).Unix() || e.Fin != h.maintenant().Unix() ||
		!slices.Equal(e.Causes, want) || e.HTTP != 502 || e.Echecs != 5 {
		t.Errorf("coupure : %+v", e)
	}
	if err := e.Valider(h.maintenant()); err != nil {
		t.Errorf("refusée par le serveur : %v", err)
	}
	// Copie : la modifier ne change pas le suivi.
	f[0].Causes[0] = "x"
	if c.Finies()[0].Causes[0] != protocole.CauseDelai {
		t.Error("Finies renvoie le tableau interne")
	}
	// Coupure courte (< 1 min) : ignorée.
	c.Noter(context.DeadlineExceeded)
	h.avancer(30 * time.Second)
	c.Noter(nil)
	if len(c.Finies()) != 1 {
		t.Error("coupure de 30 s gardée")
	}
	// Reçues : retirées ; celles notées entre-temps restent.
	for range 3 {
		c.Noter(context.DeadlineExceeded)
		h.avancer(2 * time.Minute)
		c.Noter(nil)
	}
	c.Recues(c.Finies()[:1])
	if n := len(c.Finies()); n != 3 {
		t.Errorf("%d coupures après Recues(1), 3 attendues", n)
	}
	// Au plus MaxCoupures : les plus anciennes oubliées.
	for range 30 {
		c.Noter(context.DeadlineExceeded)
		h.avancer(2 * time.Minute)
		c.Noter(nil)
	}
	if n := len(c.Finies()); n != protocole.MaxCoupures {
		t.Errorf("%d coupures gardées", n)
	}
	// Coupures nil : sans effet.
	var rien *Coupures
	rien.Noter(errors.New("x"))
	rien.Recues(nil)
	if rien.Finies() != nil {
		t.Error("nil")
	}
}

func TestCauseEchec(t *testing.T) {
	cas := []struct {
		err   error
		cause string
		code  int
	}{
		{&net.DNSError{Err: "no such host"}, protocole.CauseDNS, 0},
		{fmt.Errorf("dial: %w", syscall.ECONNREFUSED), protocole.CauseRefus, 0},
		{errors.New("connectex: No connection could be made because the target machine actively refused it."), protocole.CauseRefus, 0},
		{context.DeadlineExceeded, protocole.CauseDelai, 0},
		{fmt.Errorf("dial: %w", syscall.ENETUNREACH), protocole.CauseInjoignable, 0},
		{&url.Error{Op: "Post", URL: "https://x", Err: x509.UnknownAuthorityError{}}, protocole.CauseTLS, 0},
		{errors.New("proxyconnect tcp: dial tcp 10.0.0.1:3128: connection refused"), protocole.CauseProxy, 0},
		{&ErreurHTTP{Code: 401, Texte: "token refusé"}, protocole.CauseToken, 401},
		{&ErreurHTTP{Code: 403, Texte: "adresse non autorisée"}, protocole.CauseAdresse, 403},
		{&ErreurHTTP{Code: 403, Texte: "token lié à une autre machine"}, protocole.CauseToken, 403},
		{&ErreurHTTP{Code: 403, Texte: "<html>Forbidden</html>"}, protocole.CauseHTTP, 403},
		{&ErreurHTTP{Code: 409, Texte: "horloge"}, protocole.CauseHorloge, 409},
		{&erreurPlusTard{err: &ErreurHTTP{Code: 429, Texte: "trop de requêtes"}}, protocole.CauseLimite, 429},
		{&ErreurHTTP{Code: 503, Texte: "serveur occupé"}, protocole.CauseOccupe, 503},
		{&ErreurHTTP{Code: 503, Texte: "<html>503</html>"}, protocole.CausePasserelle, 503},
		{&ErreurHTTP{Code: 504}, protocole.CausePasserelle, 504},
		{&ErreurHTTP{Code: 500, Texte: "erreur"}, protocole.CauseHTTP, 500},
		{errors.New("autre chose"), protocole.CauseReseau, 0},
	}
	for _, c := range cas {
		if cause, code := CauseEchec(c.err); cause != c.cause || code != c.code {
			t.Errorf("%v : %s %d, attendu %s %d", c.err, cause, code, c.cause, c.code)
		}
		if !protocole.CausesConnues[c.cause] {
			t.Errorf("cause %s inconnue du serveur", c.cause)
		}
	}
}

// Expéditeur : une coupure (502 puis 204) est notée ; un lot refusé pour
// toujours (400) ne compte pas comme une coupure.
func TestExpediteurNoteCoupures(t *testing.T) {
	var reponse atomic.Int32
	reponse.Store(http.StatusBadGateway)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(int(reponse.Load()))
	}))
	defer srv.Close()
	h := &horlogeTest{t: time.Date(2026, 12, 11, 14, 0, 0, 0, time.UTC)}
	c := &Coupures{Horloge: h.maintenant}
	f := NewFile(1 << 20)
	e := NewExpediteur(f, Options{URL: srv.URL, Token: "t", Client: srv.Client(), Coupures: c,
		AttenteMin: time.Millisecond, AttenteMax: time.Millisecond})
	ctx, arreter := context.WithCancel(context.Background())
	defer arreter()
	go e.Tourner(ctx)
	f.Ajouter([]byte("lot"))
	attendre(t, func() bool { return e.Echecs.Load() >= 2 })
	h.avancer(10 * time.Minute)
	reponse.Store(http.StatusNoContent)
	attendre(t, func() bool { return e.Envoyes.Load() == 1 })
	fin := c.Finies()
	if len(fin) != 1 || fin[0].Causes[0] != protocole.CausePasserelle || fin[0].HTTP != 502 {
		t.Fatalf("coupures : %+v", fin)
	}
	reponse.Store(http.StatusBadRequest)
	f.Ajouter([]byte("lot invalide"))
	attendre(t, func() bool { return e.Rejetes.Load() == 1 })
	h.avancer(10 * time.Minute)
	// Réponse changée AVANT l'ajout (sinon, machine chargée, le lot
	// pouvait partir encore en 400 et être rejeté : test instable).
	reponse.Store(http.StatusNoContent)
	f.Ajouter([]byte("lot"))
	attendre(t, func() bool { return e.Envoyes.Load() == 2 })
	if n := len(c.Finies()); n != 1 {
		t.Errorf("lot rejeté compté comme coupure : %d", n)
	}
}
