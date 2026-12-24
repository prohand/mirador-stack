// SPDX-License-Identifier: GPL-3.0-or-later

package adresses

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestClientLAN(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/ailleurs", http.StatusFound)
	}))
	defer srv.Close()
	if _, err := ClientLAN(time.Second).Get(srv.URL); err == nil {
		t.Error("boucle locale jointe")
	}
	avant := RefusLocal
	defer func() { RefusLocal = avant }()
	RefusLocal = func(net.IP) bool { return false }
	r, err := ClientLAN(time.Second).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Body.Close()
	if r.StatusCode != http.StatusFound {
		t.Errorf("redirection suivie : %d", r.StatusCode)
	}
}
