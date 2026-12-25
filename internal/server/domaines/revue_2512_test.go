// SPDX-License-Identifier: GPL-3.0-or-later

package domaines

import (
	"net/http"
	"testing"
)

// Revue du 25/12, n° 32 : 3 redirections au plus, la troisième comprise ;
// jamais vers autre chose que https.
func TestRDAPTroisRedirections(t *testing.T) {
	suivre := clientRDAP().CheckRedirect
	vers, _ := http.NewRequest(http.MethodGet, "https://rdap.example/x", nil)
	for n, ok := range map[int]bool{1: true, 3: true, 4: false} {
		if err := suivre(vers, make([]*http.Request, n)); (err == nil) != ok {
			t.Errorf("redirection n° %d : %v", n, err)
		}
	}
	vers.URL.Scheme = "http"
	if suivre(vers, make([]*http.Request, 1)) == nil {
		t.Error("redirection vers http acceptée")
	}
}
