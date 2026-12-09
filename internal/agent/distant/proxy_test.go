// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/envoi"
	"mirador-stack/internal/protocole"
)

// Proxy de l'interface (SPEC § 174) : appliqué, sans identifiant.
func TestAppliquerProxy(t *testing.T) {
	b := base()
	b.Proxy = "http://local.lan:3128"
	for _, c := range []struct {
		doc, attendu string
		ok           bool
	}{
		{`{"proxy":"http://proxy.lan:3128"}`, "http://proxy.lan:3128", true},
		{`{"proxy":"direct"}`, "direct", true},
		{`{"proxy":""}`, "http://local.lan:3128", true}, // vide : réglage local
		{`{}`, "http://local.lan:3128", true},
		{`{"proxy":"http://u:p@proxy.lan:3128"}`, "", false}, // mot de passe : agent.conf seulement
		{`{"proxy":"proxy.lan"}`, "", false},
	} {
		d, err := Decoder(strings.NewReader(c.doc))
		if err != nil {
			t.Fatal(err)
		}
		a, err := Appliquer(b, d)
		if (err == nil) != c.ok {
			t.Errorf("%s : %v", c.doc, err)
			continue
		}
		if c.ok && a.Proxy != c.attendu {
			t.Errorf("%s : proxy %q, attendu %q", c.doc, a.Proxy, c.attendu)
		}
	}
	if s := ProxyLisible("http://agent:secret@proxy.lan:3128"); strings.Contains(s, "secret") {
		t.Errorf("mot de passe dans le journal : %s", s)
	}
}

// Proxy de l'interface qui ne mène pas au serveur : après le délai, l'agent
// revient au réglage local et le serveur le revoit (une erreur de saisie ne
// coupe jamais une machine).
func TestProxyRetourLocal(t *testing.T) {
	var battements atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if r.URL.Path == protocole.CheminBattement {
			battements.Add(1)
		}
		if r.Method == http.MethodGet && r.URL.Path == protocole.CheminConfig {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	t.Cleanup(func() { envoi.ReglerProxy(nil, false) })

	locale := config.Defaut()
	locale.Serveur = srv.URL
	locale.Proxy = "direct"
	cfg := locale
	cfg.Proxy = "http://127.0.0.1:1" // injoignable
	ReglerProxy(cfg.Proxy)

	l := &Lien{Cfg: cfg, Locale: locale, Token: "x", Client: &http.Client{Transport: envoi.TransportServeur(), Timeout: time.Second},
		Journal: slog.New(slog.DiscardHandler), Redemarrer: func(string) {}}
	l.ReglerRythmes(50*time.Millisecond, time.Hour, time.Hour, time.Hour, time.Hour)
	l.delaiProxy = 300 * time.Millisecond
	ctx, fin := context.WithTimeout(context.Background(), 3*time.Second)
	defer fin()
	go l.Tourner(ctx)

	time.Sleep(200 * time.Millisecond)
	if n := battements.Load(); n != 0 {
		t.Fatalf("%d battement(s) reçus par un proxy injoignable", n)
	}
	for ctx.Err() == nil && battements.Load() == 0 {
		time.Sleep(20 * time.Millisecond)
	}
	if battements.Load() == 0 {
		t.Fatal("pas de retour au réglage local : serveur jamais rejoint")
	}
}
