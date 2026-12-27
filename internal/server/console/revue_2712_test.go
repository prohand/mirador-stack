// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Revue des pages ouvertes à tous (SPEC § 439).

func TestFormulairesPublicsPetits(t *testing.T) {
	b := nouveauBanc(t)
	b.premierAdmin("admin", mdpAdmin)
	// Nom énorme : jamais renvoyé en entier (avant : 1 Mo envoyé, 5 Mo rendus).
	code, page, _ := b.post(b.client(), "/login", url.Values{"nom": {strings.Repeat(`"`, 10000)}, "mot_de_passe": {"x"}})
	if code != http.StatusUnauthorized || len(page) > 20000 || strings.Count(page, "&#34;") > 64 {
		t.Errorf("nom énorme : %d, page de %d octets", code, len(page))
	}
	for _, p := range []string{"/login", "/login/code", "/login/passkey", "/login/passkey-challenge", "/login/passkey-only", "/login/2fa-setup", "/logout", "/first-admin"} {
		if code, _, _ := b.post(b.client(), p, url.Values{"x": {strings.Repeat("a", corpsConnexion)}}); code != http.StatusRequestEntityTooLarge {
			t.Errorf("%s : corps trop gros accepté (%d)", p, code)
		}
	}
}

// Corps qui n'arrive pas : la connexion est rendue vite. Corps normal : le
// contexte de la requête reste valable après la lecture.
func TestFormulaireLent(t *testing.T) {
	if testing.Short() {
		t.Skip("attend le délai")
	}
	t.Parallel()
	s := httptest.NewServer(petitCorps(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(20 * time.Millisecond)
		if r.Context().Err() == nil {
			fmt.Fprint(w, r.PostFormValue("nom"))
		}
	}))
	defer s.Close()
	c, err := net.Dial("tcp", s.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(delaiConnexion + 5*time.Second))
	entete := "POST /login HTTP/1.1\r\nHost: x\r\nContent-Type: application/x-www-form-urlencoded\r\nContent-Length: %d\r\n\r\n%s"
	fmt.Fprintf(c, entete, 7, "nom=bob")
	l := bufio.NewReader(c)
	r, err := http.ReadResponse(l, nil)
	if err != nil || r.StatusCode != 200 || r.ContentLength != 3 {
		t.Fatalf("formulaire normal : %v %v", r, err)
	}
	_, _ = l.Discard(3)
	debut := time.Now()
	fmt.Fprintf(c, entete, 100, "nom=")
	if r, err = http.ReadResponse(l, nil); err != nil || r.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("formulaire lent : %v %v", r, err)
	}
	if d := time.Since(debut); d > delaiConnexion+2*time.Second {
		t.Errorf("place rendue après %s", d)
	}
}

// Connexion unique : un inconnu ne fait pas travailler le fournisseur sans
// fin, et le mot de passe reste utilisable.
func TestOIDCLimite(t *testing.T) {
	b := nouveauBanc(t)
	i := nouvelIdP(t, b.h.maintenant)
	b.premierAdmin("admin", mdpAdmin)
	b.reglerSSO(i)
	c, acceptes := b.client(), 0
	for n := 0; n < 100; n++ {
		if code, _, h := b.get(c, "/login/oidc"); code == http.StatusSeeOther {
			u, _ := url.Parse(h.Get("Location"))
			if code, _, _ := b.get(c, "/login/oidc/callback?code=faux&state="+url.QueryEscape(u.Query().Get("state"))); code != http.StatusTooManyRequests {
				acceptes++
			}
		}
	}
	if acceptes == 0 || acceptes > oidcMinute/2 {
		t.Errorf("%d codes essayés chez le fournisseur en une minute", acceptes)
	}
	if code, _, h := b.post(b.client(), "/login", url.Values{"nom": {"admin"}, "mot_de_passe": {mdpAdmin}}); code != http.StatusSeeOther || h.Get("Location") != "/login/code" {
		t.Errorf("mot de passe après la rafale : %d", code)
	}
}

// Fournisseur en panne : une seule découverte par quart de minute.
func TestOIDCEnPanne(t *testing.T) {
	b := nouveauBanc(t)
	n := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n++
		http.Error(w, "panne", http.StatusBadGateway)
	}))
	defer s.Close()
	r, t0 := ReglagesOIDC{Emetteur: s.URL}, b.h.maintenant()
	for k := 0; k < 5; k++ {
		if _, err := b.c.fournisseurOIDC(t.Context(), r, t0); err == nil {
			t.Fatal("panne non vue")
		}
	}
	vu := n
	if _, err := b.c.fournisseurOIDC(t.Context(), r, t0.Add(dureeRate)); err == nil || n != 2*vu {
		t.Errorf("%d puis %d découvertes", vu, n)
	}
}

// Envois de Stalwart : des envois lents d'inconnus ne prennent pas la place
// du vrai serveur.
func TestPlacesMailReservees(t *testing.T) {
	var p placesMail
	p.reconnaitre("vrai")
	for i := 0; i < envoisMail; i++ {
		if _, ok := p.prendre(t.Context(), fmt.Sprintf("inconnu%d", i)); !ok {
			t.Fatal("place refusée")
		}
	}
	court, fin := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer fin()
	if _, ok := p.prendre(court, "un de plus"); ok {
		t.Error("place en trop")
	}
	rendre, ok := p.prendre(t.Context(), "vrai")
	if !ok {
		t.Fatal("le vrai serveur attend")
	}
	rendre()
	if len(p.pris) != envoisMail {
		t.Error("place pas rendue")
	}
}
