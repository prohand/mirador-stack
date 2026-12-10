// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

// Revue du 10/12 (SPEC § 181) : X-Forwarded-For en plusieurs lignes. Le
// client en envoie une lui-même, le proxy ajoute la sienne à la suite :
// c'est la dernière adresse de la dernière ligne qui compte.
func TestIPClientPlusieursLignes(t *testing.T) {
	proxys := []netip.Prefix{netip.MustParsePrefix("172.30.0.1/32")}
	var vue netip.Addr
	h := IPClient(proxys)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { vue = AdresseClient(r) }))
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "172.30.0.1:40000"
	r.Header.Add("X-Forwarded-For", "1.2.3.4")      // écrit par le client
	r.Header.Add("X-Forwarded-For", "198.51.100.9") // ajouté par le proxy
	h.ServeHTTP(httptest.NewRecorder(), r)
	if vue.String() != "198.51.100.9" {
		t.Errorf("adresse vue : %s, attendu 198.51.100.9 (ligne du proxy)", vue)
	}
	// Plusieurs adresses par ligne : toujours la toute dernière.
	r = httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "172.30.0.1:40000"
	r.Header.Add("X-Forwarded-For", "1.2.3.4, 5.6.7.8")
	r.Header.Add("X-Forwarded-For", "10.0.0.1, 198.51.100.10")
	h.ServeHTTP(httptest.NewRecorder(), r)
	if vue.String() != "198.51.100.10" {
		t.Errorf("adresse vue : %s, attendu 198.51.100.10", vue)
	}
}
