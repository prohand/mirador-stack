// SPDX-License-Identifier: GPL-3.0-or-later

package envoi

import (
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"
)

// proxyEssai : petit proxy HTTP qui ne fait que CONNECT (tunnel), comme un
// proxy d'entreprise ; il note l'en-tête Proxy-Authorization reçu.
func proxyEssai(t *testing.T) (*httptest.Server, *atomic.Int32, *atomic.Value) {
	t.Helper()
	var tunnels atomic.Int32
	var auth atomic.Value
	auth.Store("")
	p := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			http.Error(w, "CONNECT seulement", http.StatusMethodNotAllowed)
			return
		}
		tunnels.Add(1)
		auth.Store(r.Header.Get("Proxy-Authorization"))
		dst, err := net.DialTimeout("tcp", r.Host, 5*time.Second)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		c, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			dst.Close()
			return
		}
		_, _ = io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\n")
		go func() { _, _ = io.Copy(dst, c); dst.Close() }()
		_, _ = io.Copy(c, dst)
		c.Close()
	}))
	t.Cleanup(p.Close)
	return p, &tunnels, &auth
}

// Proxy imposé (MIRADOR_PROXY, SPEC § 174) : les échanges avec le serveur
// passent par le tunnel, avec l'identifiant donné ; « direct » n'y passe pas.
func TestProxyImpose(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer srv.Close()
	p, tunnels, auth := proxyEssai(t)
	t.Cleanup(func() { ReglerProxy(nil, false) })

	client := func() *http.Client {
		tr := TransportServeur()
		pool := x509.NewCertPool()
		pool.AddCert(srv.Certificate())
		tr.TLSClientConfig.RootCAs = pool
		return &http.Client{Transport: tr, Timeout: 5 * time.Second}
	}
	appel := func() {
		t.Helper()
		resp, err := client().Get(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("HTTP %d", resp.StatusCode)
		}
	}

	u, _ := url.Parse(p.URL)
	u.User = url.UserPassword("agent", "mot de passe")
	ReglerProxy(u, false)
	appel()
	if tunnels.Load() != 1 {
		t.Fatalf("%d tunnel(s), 1 attendu", tunnels.Load())
	}
	if a, _ := auth.Load().(string); a == "" {
		t.Error("identifiant du proxy non envoyé")
	}

	ReglerProxy(nil, true) // « direct »
	appel()
	if tunnels.Load() != 1 {
		t.Fatalf("« direct » : passé par le proxy (%d tunnels)", tunnels.Load())
	}

	// Proxy injoignable : erreur (pas de repli silencieux en direct).
	ReglerProxy(&url.URL{Scheme: "http", Host: "127.0.0.1:1"}, false)
	if _, err := client().Get(srv.URL); err == nil {
		t.Fatal("proxy injoignable : la requête est passée quand même")
	}
}
