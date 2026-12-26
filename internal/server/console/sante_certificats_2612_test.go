// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
)

// SPEC § 391 : page Santé, un certificat court et sain n'est plus en rouge.
func TestSanteCertificatCourt(t *testing.T) {
	const jour = 24 * time.Hour
	cle, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	t0 := time.Unix(1_790_000_000, 0)
	for _, c := range []struct {
		duree, reste          time.Duration
		etat, alerte, chiffre string
	}{
		{jour, 20 * time.Hour, "ok", "", "20 h"},
		{jour, 5 * time.Hour, "attention", "", "5 h"},
		{jour, time.Hour, "erreur", "expire dans 1 h", "1 h"},
		{90 * jour, 60 * jour, "ok", "", "60 j"},
		{90 * jour, 20 * jour, "attention", "", "20 j"},
		{90 * jour, 5 * jour, "erreur", "expire dans 5 j", "5 j"},
	} {
		b := nouveauBanc(t)
		m := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: t0.Add(c.reste - c.duree), NotAfter: t0.Add(c.reste)}
		der, err := x509.CreateCertificate(rand.Reader, m, m, &cle.PublicKey, cle)
		if err != nil {
			t.Fatal(err)
		}
		certif := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
		if _, err := b.c.db.Exec(`INSERT INTO machines(id, nom, statut, type, cree_le) VALUES (77, 'collecteur-lan', 'approuvee', 'collecteur', 1)`); err != nil {
			t.Fatal(err)
		}
		if _, err := b.c.db.Exec(`INSERT INTO certificats_syslog(machine_id, nom, csr, csr_recue_le, certificat, fin) VALUES (77, 'syslog.lan', 'x', 1, ?, ?)`,
			certif, m.NotAfter.Unix()); err != nil {
			t.Fatal(err)
		}
		l := b.c.ligneCertificats(context.Background(), t0)
		if l.Etat != c.etat || l.Alerte != c.alerte || len(l.Chiffres) == 0 || l.Chiffres[0].Valeur != c.chiffre {
			t.Errorf("%s, reste %s : %s %q %+v", c.duree, c.reste, l.Etat, l.Alerte, l.Chiffres)
		}
		if a := i18n.Message(i18n.EN, l.Alerte); strings.Contains(a, "expire dans") || strings.HasSuffix(a, " j") {
			t.Errorf("pas traduit : %q", a)
		}
	}
}
