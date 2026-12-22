// SPDX-License-Identifier: GPL-3.0-or-later

package sondes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Page d'erreur qui n'en finit pas : l'échec est rendu tout de suite, avec
// le code (revue du 22/12, SPEC § 285).
func TestCodeInattenduSansLireLeCorps(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	debut := time.Now()
	r := Essayer(context.Background(), Sonde{Type: HTTP, Cible: srv.URL}, Options{})
	if r.OK || r.Code != 502 || time.Since(debut) > 2*time.Second {
		t.Fatalf("%+v en %v", r, time.Since(debut))
	}
}
