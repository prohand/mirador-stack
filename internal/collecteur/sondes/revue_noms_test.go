// SPDX-License-Identifier: GPL-3.0-or-later

package sondes

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"mirador-stack/internal/agent/config"
)

// SPEC § 181 (revue du 10/12) : sujet et émetteur d'un certificat non
// vérifié (choisis par le service sondé) nettoyés et coupés à 128 octets
// avant de devenir des étiquettes.
func TestSujetEtEmetteurNettoyes(t *testing.T) {
	sansControleLAN(t)
	cle, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	long := strings.Repeat("é", 300) + "\n\x01\x7f"
	modele := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		Subject: pkix.Name{CommonName: long}, Issuer: pkix.Name{CommonName: long}}
	der, err := x509.CreateCertificate(rand.Reader, modele, modele, &cle.PublicKey, cle)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: cle}}}
	srv.StartTLS()
	defer srv.Close()
	r, err := Sonder(context.Background(), config.Sonde{Machine: "nas", Adresse: strings.TrimPrefix(srv.URL, "https://")})
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{r.Sujet, r.Emetteur} {
		if len(v) > tailleMaxNom || v == "" || !utf8.ValidString(v) || strings.ContainsAny(v, "\n\x01\x7f") {
			t.Errorf("étiquette non nettoyée (%d octets) : %q", len(v), v)
		}
	}
}
