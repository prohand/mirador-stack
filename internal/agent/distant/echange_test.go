// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"crypto/tls"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/protocole"
)

// SPEC § 575 : l'agent dit l'échange de clés de sa liaison au battement ; pas
// encore connu au premier, il en refait un aussitôt, une seule fois.
func TestBattementEchange(t *testing.T) {
	for _, x := range []struct {
		nom      string
		echanges []tls.CurveID
		clair    bool
		voulu    string
	}{{"par défaut", nil, false, "X25519MLKEM768"}, {"ancien proxy", []tls.CurveID{tls.X25519}, false, "X25519"}, {"sans HTTPS", nil, true, ""}} {
		var recus []string
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			recus = append(recus, r.Header.Get(protocole.EnteteEchange))
			w.WriteHeader(http.StatusNoContent)
		}))
		srv.TLS = &tls.Config{CurvePreferences: x.echanges}
		if x.clair {
			srv.Start()
		} else {
			srv.StartTLS()
		}
		l := &Lien{Cfg: config.Agent{Serveur: srv.URL}, Token: "t", Client: srv.Client(), Journal: slog.New(slog.NewTextHandler(io.Discard, nil)), confirme: make(chan struct{})}
		if err := l.battre(t.Context()); err != nil {
			t.Fatal(x.nom, err)
		}
		if l.echangeADire() != (x.voulu != "") {
			t.Error(x.nom, ": second battement", l.echangeADire())
		}
		if err := l.battre(t.Context()); err != nil {
			t.Fatal(x.nom, err)
		}
		if len(recus) != 2 || recus[0] != "" || recus[1] != x.voulu || l.echangeADire() {
			t.Errorf("%s : %q, encore à dire : %v", x.nom, recus, l.echangeADire())
		}
		srv.Close()
	}
}
