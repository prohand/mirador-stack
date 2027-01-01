// SPDX-License-Identifier: GPL-3.0-or-later

package prom

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
)

// Le message d'une lecture en échec va dans le journal, donc dans les logs :
// la clé posée dans l'adresse n'y est pas (SPEC § 592).
func TestErreurSansCle(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }))
	defer srv.Close()
	ferme := httptest.NewServer(http.NotFoundHandler())
	ferme.Close()
	for _, c := range []struct{ adresse, motif string }{{srv.URL, "http"}, {ferme.URL, "refuse"}} {
		l := Nouveau(config.Exporteur{Nom: "nut", Machine: "onduleur", Adresse: c.adresse + "/metrics?key=secret-de-test"})
		_, err := l.Lire(t.Context(), metrics.NewBatch(8, nil))
		l.Fermer()
		if err == nil || strings.Contains(err.Error(), "secret-de-test") || !strings.Contains(err.Error(), c.adresse+"/metrics…") {
			t.Errorf("message : %v", err)
		}
		if m := Motif(err); m != c.motif {
			t.Errorf("motif %q, attendu %q (%v)", m, c.motif, err)
		}
	}
}
