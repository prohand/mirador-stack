// SPDX-License-Identifier: GPL-3.0-or-later

package certsyslog

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"testing"
	"time"
)

// Revue du 25/12, n° 70 : un certificat de 24 h (autorité interne) était
// toujours « à moins de 30 jours » de sa fin : redemandé chaque minute.
func TestRenouvellementCertificatCourt(t *testing.T) {
	const jour = 24 * time.Hour
	for _, c := range []struct {
		duree    time.Duration
		pas      time.Duration
		passages int
		veut     []time.Duration // commandes, depuis le début
	}{
		{jour, time.Minute, 60 * 40, []time.Duration{0, 16*time.Hour + time.Minute, 32*time.Hour + 2*time.Minute}},
		{45 * jour, time.Hour, 24 * 40, []time.Duration{0, 30*jour + time.Hour}},
		{90 * jour, time.Hour, 24 * 70, []time.Duration{0, 60*jour + time.Hour}},
		{365 * jour, 6 * time.Hour, 4 * 340, []time.Duration{0, 335*jour + 6*time.Hour}},
	} {
		ctx, db, nom := context.Background(), baseTest(t), "syslog.lan.exemple.org"
		csr, _ := csrTest(t, nom)
		debut := time.Unix(1_790_000_000, 0)
		t0 := debut
		if err := NoterCSR(ctx, db, 7, csr, t0); err != nil {
			t.Fatal(err)
		}
		cleCA, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		var commandes []time.Duration
		g := &Gestionnaire{DB: db, Maintenant: func() time.Time { return t0 },
			NomDe: func(context.Context, int64) (string, error) { return nom, nil },
			Emetteur: emetteurFn(func(_ context.Context, nom string, der []byte) (string, error) {
				commandes = append(commandes, t0.Sub(debut))
				req, err := x509.ParseCertificateRequest(der)
				if err != nil {
					return "", err
				}
				m := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{nom}, NotBefore: t0, NotAfter: t0.Add(c.duree)}
				cert, err := x509.CreateCertificate(rand.Reader, m, m, req.PublicKey, cleCA)
				return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert})), err
			})}
		for range c.passages {
			g.Passer(ctx)
			t0 = t0.Add(c.pas)
		}
		if len(commandes) != len(c.veut) {
			t.Errorf("certificat de %s : %d commandes, attendu %d", c.duree, len(commandes), len(c.veut))
			continue
		}
		for i, d := range commandes {
			if d != c.veut[i] {
				t.Errorf("certificat de %s : commande %d après %s, attendu %s", c.duree, i+1, d, c.veut[i])
			}
		}
	}
}
