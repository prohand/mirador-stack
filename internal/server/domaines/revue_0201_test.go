// SPDX-License-Identifier: GPL-3.0-or-later

package domaines

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Annuaire de l'IANA en panne au moment de le relire : celui d'avant sert
// encore, au lieu d'une erreur pour tous les domaines.
func TestAnnuaireEnPanneAncienGarde(t *testing.T) {
	panne, lus := false, 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if lus++; panne {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"services":[[["org"],["https://rdap.example/"]]]}`))
	}))
	defer srv.Close()
	h := time.Date(2027, 1, 2, 8, 0, 0, 0, time.UTC)
	s := &Suivi{Client: srv.Client(), Annuaire: srv.URL, Maintenant: func() time.Time { return h }}
	lire := func(nom string) bool {
		u, err := s.serveur(t.Context(), nom)
		return err == nil && u == "https://rdap.example/"
	}
	if !lire("example.org") {
		t.Fatal("annuaire pas lu")
	}
	panne, h = true, h.Add(8*24*time.Hour)
	for range 3 {
		if !lire("example.org") {
			t.Error("ancien annuaire pas réutilisé")
		}
	}
	if lus != 2 {
		t.Errorf("%d lectures : une seule par heure pendant la panne", lus-1)
	}
	panne, h = false, h.Add(61*time.Minute)
	if !lire("example.org") || lus != 3 {
		t.Errorf("annuaire pas relu après la panne (%d lectures)", lus)
	}
}
