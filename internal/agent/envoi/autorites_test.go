// SPDX-License-Identifier: GPL-3.0-or-later

package envoi

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// certificat fabrique un certificat signé par parent (auto-signé si nil).
func certificat(t *testing.T, nom string, ca bool, parent *x509.Certificate, clePARENT *ecdsa.PrivateKey) (*x509.Certificate, *ecdsa.PrivateKey, []byte) {
	t.Helper()
	cle, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	modele := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: nom},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: ca, BasicConstraintsValid: true,
	}
	if ca {
		modele.KeyUsage = x509.KeyUsageCertSign
	} else {
		modele.IPAddresses = []net.IP{net.IPv4(127, 0, 0, 1)}
		modele.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	}
	signataire, cleSignature := modele, cle
	if parent != nil {
		signataire, cleSignature = parent, clePARENT
	}
	der, err := x509.CreateCertificate(rand.Reader, modele, signataire, &cle.PublicKey, cleSignature)
	if err != nil {
		t.Fatal(err)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return c, cle, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func TestChargerAutorites(t *testing.T) {
	t.Cleanup(func() { autorites.Store(nil) })
	ca, cleCA, pemCA := certificat(t, "PKI interne", true, nil, nil)
	srvCert, cleSrv, _ := certificat(t, "mirador.interne", false, ca, cleCA)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{srvCert.Raw}, PrivateKey: cleSrv}}}
	srv.StartTLS()
	defer srv.Close()

	appeler := func() error {
		c := &http.Client{Transport: TransportServeur(), Timeout: 5 * time.Second}
		r, err := c.Get(srv.URL)
		if err == nil {
			r.Body.Close()
		}
		return err
	}
	if appeler() == nil {
		t.Fatal("certificat d'une autorité inconnue accepté")
	}
	dir := t.TempDir()
	fichier := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(fichier, append([]byte("commentaire\n"), pemCA...), 0o600); err != nil {
		t.Fatal(err)
	}
	if n, err := ChargerAutorites(fichier); err != nil || n != 1 {
		t.Fatalf("chargement : %d %v", n, err)
	}
	if err := appeler(); err != nil {
		t.Fatalf("autorité interne refusée : %v", err)
	}

	// Refus : certificat qui n'est pas une autorité, fichier sans PEM, absent.
	_, _, pemFeuille := certificat(t, "feuille", false, ca, cleCA)
	for nom, contenu := range map[string][]byte{"feuille.pem": pemFeuille, "vide.pem": []byte("rien")} {
		f := filepath.Join(dir, nom)
		if err := os.WriteFile(f, contenu, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ChargerAutorites(f); err == nil {
			t.Errorf("%s accepté", nom)
		}
	}
	if _, err := ChargerAutorites(filepath.Join(dir, "absent.pem")); err == nil {
		t.Error("fichier absent accepté")
	}
}
