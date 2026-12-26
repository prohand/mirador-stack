// SPDX-License-Identifier: GPL-3.0-or-later

package certsyslog

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"testing"
	"time"
)

// SPEC § 391 : délais selon la durée du certificat ; toujours renouveler,
// puis signaler, puis rouge.
func TestDelais(t *testing.T) {
	const jour = 24 * time.Hour
	cle, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	for _, c := range []struct{ duree, renouveler, signaler, rouge time.Duration }{
		{365 * jour, 30 * jour, 14 * jour, 7 * jour},
		{90 * jour, 30 * jour, 14 * jour, 7 * jour},
		{45 * jour, 15 * jour, 7 * jour, 84 * time.Hour},
		{jour, 8 * time.Hour, 224 * time.Minute, 112 * time.Minute},
	} {
		debut := time.Unix(1_790_000_000, 0)
		m := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: debut, NotAfter: debut.Add(c.duree)}
		der, err := x509.CreateCertificate(rand.Reader, m, m, &cle.PublicKey, cle)
		if err != nil {
			t.Fatal(err)
		}
		r, s, g := Delais(string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})))
		if r != c.renouveler || s != c.signaler || g != c.rouge {
			t.Errorf("certificat de %s : %s, %s, %s", c.duree, r, s, g)
		}
	}
	if r, s, _ := Delais("abîmé"); r != 30*jour || s != 14*jour {
		t.Errorf("certificat illisible : %s, %s", r, s)
	}
}
