// SPDX-License-Identifier: GPL-3.0-or-later

package sondes

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Revue du 25/12, n° 32 : 3 redirections au plus (SPEC § 67). La troisième
// était refusée : fausse panne pour http → https → www → /fr/.
func TestTroisRedirections(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var reste int
		if _, _ = fmt.Sscanf(r.URL.Path, "/%d", &reste); reste > 0 {
			http.Redirect(w, r, fmt.Sprintf("/%d", reste-1), http.StatusFound)
		}
	}))
	defer srv.Close()
	for n, ok := range map[int]bool{0: true, 1: true, 2: true, 3: true, 4: false} {
		_, err := essaiHTTP(context.Background(), Sonde{Type: HTTP, Cible: fmt.Sprintf("%s/%d", srv.URL, n)}, Options{})
		if (err == nil) != ok {
			t.Errorf("%d redirections : %v", n, err)
		}
	}
}

// Revue du 25/12, n° 55 : la suite d'une redirection échoue (site suivant en
// panne) : l'échéance du certificat du site sondé reste connue.
func TestEcheanceApresRedirectionRatee(t *testing.T) {
	mort := httptest.NewServer(nil)
	mort.Close()
	srv := httptest.NewTLSServer(http.RedirectHandler(mort.URL, http.StatusFound))
	defer srv.Close()
	r, err := essaiHTTP(context.Background(), Sonde{Type: HTTP, Cible: srv.URL, NonVerifie: true}, Options{})
	if err == nil || !r.FinCertificat.Equal(srv.Certificate().NotAfter) {
		t.Errorf("échéance %v, erreur %v", r.FinCertificat, err)
	}
}
