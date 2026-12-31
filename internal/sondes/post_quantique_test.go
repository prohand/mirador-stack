// SPDX-License-Identifier: GPL-3.0-or-later

package sondes

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"
)

// SPEC § 575 : l'échange de clés du site sondé, pas celui du site où il
// renvoie ; rien pour un site sans HTTPS.
func TestSondePostQuantique(t *testing.T) {
	site := func(echanges []tls.CurveID, h http.HandlerFunc) string {
		srv := httptest.NewUnstartedServer(h)
		srv.TLS = &tls.Config{CurvePreferences: echanges}
		srv.StartTLS()
		t.Cleanup(srv.Close)
		return srv.URL
	}
	vide := func(http.ResponseWriter, *http.Request) {}
	ancien := []tls.CurveID{tls.X25519}
	recent, vieux := site(nil, vide), site(ancien, vide)
	clair := httptest.NewServer(http.HandlerFunc(vide))
	defer clair.Close()
	for _, x := range []struct{ nom, cible, voulu string }{
		{"récent", recent, "oui"}, {"ancien", vieux, "non"}, {"HTTP", clair.URL, "absent"}, {"fermé", "https://127.0.0.1:1/", "absent"},
		{"ancien qui renvoie vers un récent", site(ancien, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, recent, http.StatusFound) }), "non"},
		{"page d'erreur", site(nil, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }), "oui"},
	} {
		s := Sonde{Nom: "x", Type: HTTP, Cible: x.cible, NonVerifie: true}
		lu := "absent"
		if v, ok := Valeurs(s, Essayer(t.Context(), s, Options{}))["mirador_sonde_post_quantique"]; ok {
			lu = map[float64]string{0: "non", 1: "oui"}[v]
		}
		if lu != x.voulu {
			t.Errorf("%s : %s, voulu %s", x.nom, lu, x.voulu)
		}
	}
}
