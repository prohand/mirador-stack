// SPDX-License-Identifier: GPL-3.0-or-later

package sondes

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"testing"
	"time"
)

// SPEC § 607 : vrais certificats vérifiés par Go. Seules les autorités
// publiques comptent, jamais la clé du site.
func TestAutoriteP256(t *testing.T) {
	type paire struct {
		c *x509.Certificate
		k crypto.Signer
	}
	ec := func(c elliptic.Curve) crypto.Signer { k, _ := ecdsa.GenerateKey(c, rand.Reader); return k }
	p256, p384 := func() crypto.Signer { return ec(elliptic.P256()) }, func() crypto.Signer { return ec(elliptic.P384()) }
	serie := int64(0)
	// emettre : certificat de la clé k, signé par « par » (nil : par lui-même).
	emettre := func(nom string, k crypto.Signer, par *paire, autorite, inscrit bool) *paire {
		serie++
		m := &x509.Certificate{SerialNumber: big.NewInt(serie), Subject: pkix.Name{CommonName: nom}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
			IsCA: autorite, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
		if !autorite {
			m.DNSNames, m.KeyUsage = []string{nom}, x509.KeyUsageDigitalSignature
		}
		if inscrit {
			m.ExtraExtensions = []pkix.Extension{{Id: oidSCT, Value: []byte{4, 0}}}
		}
		if par == nil {
			par = &paire{m, k}
		}
		brut, err := x509.CreateCertificate(rand.Reader, m, par.c, k.Public(), par.k)
		if err != nil {
			t.Fatal(err)
		}
		c, err := x509.ParseCertificate(brut)
		if err != nil {
			t.Fatal(err)
		}
		return &paire{c, k}
	}
	cleRSA, _ := rsa.GenerateKey(rand.Reader, 2048)
	_, cleEd, _ := ed25519.GenerateKey(rand.Reader)
	rsaRacine, r384, r256 := emettre("racine RSA", cleRSA, nil, true, false), emettre("racine 384", p384(), nil, true, false), emettre("racine 256", p256(), nil, true, false)
	i384, i256 := emettre("inter 384", p384(), r384, true, false), emettre("inter 256", p256(), r384, true, false)
	// Même autorité intermédiaire (même clé), signée par deux racines.
	cle := p384()
	croise1, croise2 := emettre("croisée", cle, r256, true, false), emettre("croisée", cle, rsaRacine, true, false)
	for _, x := range []struct {
		nom      string
		par      *paire
		inscrit  bool
		racines  []*paire
		inters   []*paire
		attendu  bool
		verifier bool
	}{
		{"tout en P-384", i384, true, []*paire{r384}, []*paire{i384}, false, true},
		{"racine RSA", rsaRacine, true, []*paire{rsaRacine}, nil, false, true},
		{"intermédiaire P-256", i256, true, []*paire{r384}, []*paire{i256}, true, true},
		{"racine P-256", r256, true, []*paire{r256}, nil, true, true},
		{"autorité privée en P-256", i256, false, []*paire{r384}, []*paire{i256}, false, true},
		{"certificat croisé, un chemin sans P-256", croise1, true, []*paire{r256, rsaRacine}, []*paire{croise1, croise2}, false, true},
		{"certificat croisé, P-256 seul", croise1, true, []*paire{r256}, []*paire{croise1, croise2}, true, true},
		{"certificat pas vérifié", i256, true, nil, nil, false, false},
	} {
		// Clé du site en P-256, puis Ed25519 : sans effet.
		for _, k := range []crypto.Signer{p256(), cleEd} {
			site := emettre("site.example.org", k, x.par, false, x.inscrit)
			e := &tls.ConnectionState{PeerCertificates: []*x509.Certificate{site.c}}
			if x.verifier {
				o := x509.VerifyOptions{DNSName: "site.example.org", Roots: x509.NewCertPool(), Intermediates: x509.NewCertPool()}
				for _, r := range x.racines {
					o.Roots.AddCert(r.c)
				}
				for _, i := range x.inters {
					o.Intermediates.AddCert(i.c)
				}
				var err error
				if e.VerifiedChains, err = site.c.Verify(o); err != nil {
					t.Fatal(x.nom, err)
				}
			}
			if got := autoriteP256(e); got != x.attendu {
				t.Errorf("%s : %v", x.nom, got)
			}
		}
	}
	s := Sonde{Nom: "x", Type: HTTP, Cible: "https://site.example.org/"}
	if v, ok := Valeurs(s, Resultat{OK: true, AutoriteP256: true})["mirador_sonde_autorite_p256"]; !ok || v != 1 {
		t.Error("série absente")
	}
	if _, ok := Valeurs(s, Resultat{OK: true})["mirador_sonde_autorite_p256"]; ok {
		t.Error("série écrite pour rien")
	}
}
