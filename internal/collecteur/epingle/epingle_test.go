// SPDX-License-Identifier: GPL-3.0-or-later

package epingle

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

var errEcart = errors.New("certificat différent")

// lire : une demande à srv avec la règle e (nouvelle connexion à chaque fois).
func lire(t *testing.T, e *Epingle, url string) error {
	t.Helper()
	c := &http.Client{Transport: &http.Transport{TLSClientConfig: e.TLS(), DisableKeepAlives: true}}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	r, err := c.Do(req)
	if err == nil {
		_ = r.Body.Close()
	}
	return err
}

// certificat : certificat fait maison pour 127.0.0.1.
func certificat(t *testing.T) tls.Certificate {
	t.Helper()
	cle, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	modele := &x509.Certificate{SerialNumber: big.NewInt(2), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	brut, err := x509.CreateCertificate(rand.Reader, modele, modele, &cle.PublicKey, cle)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{brut}, PrivateKey: cle}
}

func TestEpingle(t *testing.T) {
	ok := func(w http.ResponseWriter, _ *http.Request) {}
	a := httptest.NewTLSServer(http.HandlerFunc(ok))
	defer a.Close()
	// b : autre certificat (httptest donne le même à tous ses serveurs).
	b := httptest.NewUnstartedServer(http.HandlerFunc(ok))
	b.TLS = &tls.Config{Certificates: []tls.Certificate{certificat(t)}}
	b.StartTLS()
	defer b.Close()
	ea := Empreinte(a.Certificate().Raw)

	// Empreinte réglée : a accepté, b refusé.
	e := Nouvelle(ea, false, errEcart)
	if err := lire(t, e, a.URL); err != nil || e.Vue() != ea {
		t.Fatalf("empreinte réglée : %v, vue %q", err, e.Vue())
	}
	if err := lire(t, e, b.URL); !errors.Is(err, errEcart) {
		t.Fatalf("autre certificat accepté : %v", err)
	}

	// Premier vu : a gardé, b refusé ensuite (même avec errors.Is).
	e = Nouvelle("", true, errEcart)
	if e.Vue() != "" {
		t.Fatal("vue avant connexion")
	}
	if err := lire(t, e, a.URL); err != nil {
		t.Fatal(err)
	}
	if err := lire(t, e, a.URL); err != nil {
		t.Fatal(err)
	}
	if err := lire(t, e, b.URL); !errors.Is(err, errEcart) {
		t.Fatalf("certificat changé accepté : %v", err)
	}

	// Ni l'un ni l'autre : CA du système, certificat de test refusé.
	if err := lire(t, Nouvelle("", false, errEcart), a.URL); err == nil {
		t.Fatal("certificat non signé accepté")
	}
}
