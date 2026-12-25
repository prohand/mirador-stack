// SPDX-License-Identifier: GPL-3.0-or-later

package sondes

import (
	"context"
	"crypto/tls"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTLSAncien(t *testing.T) {
	site := func(mini, maxi uint16, suites []uint16) string {
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		srv.Config.ErrorLog = log.New(io.Discard, "", 0)
		srv.TLS = &tls.Config{MinVersion: mini, MaxVersion: maxi, CipherSuites: suites}
		srv.StartTLS()
		t.Cleanup(srv.Close)
		return srv.URL
	}
	for _, x := range []struct {
		nom, cible string
		voulu      string
	}{
		{"TLS 1.0 accepté", site(tls.VersionTLS10, 0, nil), "oui"},
		{"TLS 1.1, vieux chiffrement seulement", site(tls.VersionTLS11, tls.VersionTLS12, []uint16{tls.TLS_RSA_WITH_AES_128_CBC_SHA}), "oui"},
		{"TLS 1.2 au moins", site(tls.VersionTLS12, 0, nil), "non"},
		{"TLS 1.3 seulement", site(tls.VersionTLS13, 0, nil), "non"},
		{"HTTP", "http://127.0.0.1:1/", "?"},
		{"fermé", "https://127.0.0.1:1/", "?"},
	} {
		r := "?"
		if v := accepteTLSAncien(t.Context(), Sonde{Type: HTTP, Cible: x.cible}, Options{}); v != nil {
			r = map[bool]string{true: "oui", false: "non"}[*v]
		}
		if r != x.voulu {
			t.Errorf("%s : %s, voulu %s", x.nom, r, x.voulu)
		}
	}
	// Dans la boucle : regardé après le premier essai (il ne l'attend pas), joint
	// aux suivants.
	ctx, fin := context.WithTimeout(t.Context(), 20*time.Second)
	defer fin()
	encore := make(chan struct{}, 2)
	encore <- struct{}{}
	n := 0
	Tourner(ctx, Sonde{Nom: "site", Type: HTTP, Cible: site(tls.VersionTLS10, 0, nil), NonVerifie: true}, Options{Maintenant: encore}, func(s Sonde, r Resultat) {
		if v, ok := Valeurs(s, r)["mirador_sonde_tls_ancien"]; ok != (n > 0) || ok && v != 1 {
			t.Errorf("essai %d : %v %v (%s)", n, v, ok, strings.TrimSpace(r.Erreur))
		}
		if n++; n == 2 {
			fin()
			return
		}
		encore <- struct{}{}
	})
	if n != 2 {
		t.Errorf("%d essais", n)
	}
}

func TestHSTS(t *testing.T) {
	for v, voulu := range map[string]bool{"": false, "max-age=31536000; includeSubDomains": true, `includeSubDomains; Max-Age="300"`: true,
		"max-age=0": false, "max-age=x": false, "preload": false} {
		if aHSTS(v) != voulu {
			t.Errorf("%q : %v", v, !voulu)
		}
	}
	final := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer final.Close()
	// L'en-tête du site sondé compte, pas celui du site où il renvoie.
	site := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Strict-Transport-Security", "max-age=300")
		http.Redirect(w, r, final.URL, http.StatusFound)
	}))
	defer site.Close()
	clair := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer clair.Close()
	panne := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }))
	defer panne.Close()
	for cible, voulu := range map[string]string{site.URL: "1", final.URL: "0", clair.URL: "absent", panne.URL: "absent"} {
		s := Sonde{Nom: "x", Type: HTTP, Cible: cible, NonVerifie: true}
		got := "absent"
		if v, ok := Valeurs(s, Essayer(t.Context(), s, Options{}))["mirador_sonde_hsts"]; ok {
			got = map[float64]string{0: "0", 1: "1"}[v]
		}
		if got != voulu {
			t.Errorf("%s : %s, voulu %s", cible, got, voulu)
		}
	}
}
