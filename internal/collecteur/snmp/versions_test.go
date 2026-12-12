// SPDX-License-Identifier: GPL-3.0-or-later

package snmp

import (
	"os"
	"syscall"
	"testing"

	"github.com/gosnmp/gosnmp"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
)

// Compatibilité maximale (SPEC § 214.6) : v1, v2c et v3 (trois niveaux,
// tous les protocoles) contre un vrai snmpd (net-snmp). Lancé seulement si
// MIRADOR_SNMPD donne son adresse (ex. 127.0.0.1:16161) ; utilisateurs et
// communauté du fichier de test décrit dans SPEC § 214.6.
func TestVersionsSNMPReel(t *testing.T) {
	adresse := os.Getenv("MIRADOR_SNMPD")
	if adresse == "" {
		t.Skip("MIRADOR_SNMPD non défini : pas de snmpd de test")
	}
	avant := controleLAN
	controleLAN = func(string, string, syscall.RawConn) error { return nil } // boucle locale du test
	t.Cleanup(func() { controleLAN = avant })
	const mdp, cle = "motdepasse1", "clechiffre1"
	v3 := func(u, auth, chiff string) config.CibleSNMP {
		c := config.CibleSNMP{Utilisateur: u, Auth: auth, MotDePasse: mdp, Chiffrement: chiff, CleChiffre: cle}
		switch {
		case auth == "":
			c.Niveau, c.MotDePasse, c.CleChiffre = config.NoAuthNoPriv, "", ""
		case chiff == "":
			c.Niveau, c.CleChiffre = config.AuthNoPriv, ""
		}
		return c
	}
	cas := map[string]config.CibleSNMP{
		"v1":                   {Version: "1", Communaute: "lecture-test"},
		"v2c":                  {Version: "2c", Communaute: "lecture-test"},
		"v3 MD5 DES":           v3("u-md5-des", "MD5", "DES"),
		"v3 SHA AES":           v3("u-sha-aes", "SHA", "AES"),
		"v3 SHA224 AES":        v3("u-sha224", "SHA224", "AES"),
		"v3 SHA256 AES":        v3("u-sha256", "SHA256", "AES"),
		"v3 SHA384 AES":        v3("u-sha384", "SHA384", "AES"),
		"v3 SHA512 AES256":     v3("u-sha512-aes256", "SHA512", "AES256"),
		"v3 SHA AES192":        v3("u-aes192", "SHA", "AES192"),
		"v3 SHA AES256C":       v3("u-aes256c", "SHA", "AES256C"),
		"v3 SHA AES192C":       v3("u-aes192c", "SHA", "AES192C"),
		"v3 authNoPriv SHA256": v3("u-authnopriv", "SHA256", ""),
		"v3 noAuthNoPriv":      v3("u-noauth", "", ""),
	}
	for nom, c := range cas {
		t.Run(nom, func(t *testing.T) {
			c.Machine, c.Adresse, c.Prereglage = "test", "192.168.1.10", "standard"
			if err := validerSNMPTest(c); err != nil {
				t.Fatalf("configuration refusée : %v", err)
			}
			c.Adresse = adresse
			src, fermer, err := OuvrirReseau(c)
			if err != nil {
				t.Fatalf("ouverture : %v", err)
			}
			defer fermer()
			b := metrics.NewBatch(64, nil)
			if err := Releve(src, "standard", b); err != nil {
				t.Fatalf("relevé : %v", err)
			}
			octets := "ifHCInOctets"
			if c.Version == "1" {
				octets = "ifInOctets" // pas de compteur 64 bits en v1
			}
			if !lotContient(b, "sysUpTime") || !lotContient(b, octets) {
				noms := map[string]int{}
				for _, x := range b.Samples {
					noms[x.Name]++
				}
				t.Errorf("sysUpTime ou %s absent : %v", octets, noms)
			}
		})
	}
	// Mauvaise clé : refusé (pas de repli silencieux vers moins sûr).
	c := v3("u-sha256", "SHA256", "AES")
	c.Machine, c.Adresse, c.Prereglage, c.CleChiffre = "test", adresse, "standard", "mauvaise-cle"
	if src, fermer, err := OuvrirReseau(c); err == nil {
		defer fermer()
		if Releve(src, "standard", metrics.NewBatch(8, nil)) == nil {
			t.Error("mauvaise clé de chiffrement acceptée")
		}
	}
}

// validerSNMPTest : contrôles de la configuration du collecteur.
func validerSNMPTest(c config.CibleSNMP) error {
	cc := config.Collecteur{Equipements: []string{c.Machine}, SNMP: []config.CibleSNMP{c}}
	return cc.Valider()
}

func lotContient(b *metrics.Batch, nom string) bool {
	for _, s := range b.Samples {
		if s.Name == nom {
			return true
		}
	}
	return false
}

// sourceV1Stricte : comme un équipement SNMP v1, un OID absent fait échouer
// toute la demande (noSuchName).
type sourceV1Stricte struct{ fauxNAS }

func (s sourceV1Stricte) Get(oids []string) (*gosnmp.SnmpPacket, error) {
	p, err := s.fauxNAS.Get(oids)
	if err != nil {
		return p, err
	}
	for _, v := range p.Variables {
		if v.Type == gosnmp.NoSuchObject {
			return &gosnmp.SnmpPacket{Error: gosnmp.NoSuchName, Variables: nil}, nil
		}
	}
	return p, nil
}

// v1 : un OID absent ne fait pas perdre les autres (relecture une à une).
func TestV1OIDAbsent(t *testing.T) {
	f := fauxNAS{}
	f.pdu("1.3.6.1.2.1.1.3.0", gosnmp.TimeTicks, uint32(100))
	src := sourceV1Stricte{f}
	b := metrics.NewBatch(16, nil)
	if err := Releve(src, "standard", b); err != nil {
		t.Fatalf("relevé : %v", err)
	}
	if !lotContient(b, "sysUpTime") {
		t.Error("sysUpTime perdu à cause d'un OID absent")
	}
}
