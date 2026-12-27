// SPDX-License-Identifier: GPL-3.0-or-later

package snmp

import (
	"maps"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/gosnmp/gosnmp"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
)

const mirUPS = "mirador_onduleur_"

// onduleurRFC : carte qui suit la norme RFC 1628, onduleur à trois phases.
func onduleurRFC() fauxNAS {
	f := fauxNAS{}
	f.pdu(rfc1628+"1.1.0", gosnmp.OctetString, []byte("Marque"))
	f.pdu(rfc1628+"1.2.0", gosnmp.OctetString, []byte("Modele 3000\x00"))
	for oid, v := range map[string]int{"2.1.0": 2, "2.2.0": 0, "2.3.0": 42, "2.4.0": 100, "2.7.0": 27, "4.1.0": 3, "9.6.0": 2700,
		"3.3.1.3.1": 231, "4.4.1.2.1": 230, "4.4.1.4.1": 300, "4.4.1.4.2": 200, "4.4.1.4.3": 100, "4.4.1.5.1": 33, "4.4.1.5.2": 22, "4.4.1.5.3": 11} {
		f.pdu(rfc1628+oid, gosnmp.Integer, v)
	}
	return f
}

// onduleurAPC : carte APC, qui répond aussi à la norme, mais mal.
func onduleurAPC() fauxNAS {
	f := onduleurRFC()
	f.pdu(rfc1628+"4.1.0", gosnmp.Integer, 1)
	f.pdu(rfc1628+"2.4.0", gosnmp.Integer, 0)
	f.pdu(apc+"1.1.1.0", gosnmp.OctetString, []byte("Smart-UPS 1500"))
	for oid, v := range map[string]int{"2.1.1.0": 2, "2.2.1.0": 97, "2.2.2.0": 24, "2.2.4.0": 1, "2.3.1.0": 973, "3.2.1.0": 234, "4.1.1.0": 2, "4.2.1.0": 233, "4.2.3.0": 25, "4.2.8.0": 241, "4.3.3.0": 254} {
		f.pdu(apc+oid, gosnmp.Gauge32, uint(v))
	}
	f.pdu(apc+"2.1.2.0", gosnmp.TimeTicks, uint32(0))
	f.pdu(apc+"2.2.3.0", gosnmp.TimeTicks, uint32(186000)) // 31 min
	return f
}

func lireOnduleur(t *testing.T, src Source) (map[string]float64, error) {
	t.Helper()
	b := metrics.NewBatch(64, nil)
	b.Reset(0)
	err := Releve(src, "onduleur", b)
	return points(b), err
}

func TestOnduleur(t *testing.T) {
	rfc := map[string]float64{"source": 3, "info|marque=Marque|modele=Modele 3000": 1, "batterie_etat": 2, "batterie_pct": 100, "batterie_celsius": 27,
		"autonomie_secondes": 2520, "sur_batterie_secondes": 0, "charge_pct": 33, "watts": 600, "watts_max": 2700, "entree_volts": 231, "sortie_volts": 230}
	deAPC := map[string]float64{"source": 3, "info|marque=APC|modele=Smart-UPS 1500": 1, "batterie_etat": 2, "batterie_pct": 97.3, "batterie_celsius": 24,
		"autonomie_secondes": 1860, "sur_batterie_secondes": 0, "charge_pct": 25.4, "watts": 241, "watts_max": 2700, "entree_volts": 234, "sortie_volts": 233}
	avec := func(m map[string]float64, plus map[string]float64, sans ...string) map[string]float64 {
		m = maps.Clone(m)
		maps.Copy(m, plus)
		for _, s := range sans {
			delete(m, s)
		}
		return m
	}
	for nom, c := range map[string]struct {
		base    func() fauxNAS
		changer func(f fauxNAS)
		veut    map[string]float64
	}{
		"norme": {onduleurRFC, func(fauxNAS) {}, rfc},
		"APC":   {onduleurAPC, func(fauxNAS) {}, deAPC},
		"APC seule": {onduleurAPC, func(f fauxNAS) {
			maps.DeleteFunc(f, func(o string, _ gosnmp.SnmpPDU) bool { return strings.HasPrefix(o, rfc1628) })
		}, avec(deAPC, nil, "watts_max")},
		"norme, coupure": {onduleurRFC, func(f fauxNAS) {
			f.pdu(rfc1628+"4.1.0", gosnmp.Integer, 5)
			f.pdu(rfc1628+"2.1.0", gosnmp.Integer, 3)
			f.pdu(rfc1628+"2.2.0", gosnmp.Integer, 95)
			f.pdu(rfc1628+"2.3.0", gosnmp.Integer, 0)
			f.pdu(rfc1628+"3.3.1.3.1", gosnmp.Integer, 0)
			f.pdu(rfc1628+"6.2.1.2.1", gosnmp.ObjectIdentifier, "."+rfc1628+"6.3.2") // sur batterie : se lit déjà
			f.pdu(rfc1628+"6.2.1.2.2", gosnmp.ObjectIdentifier, "."+rfc1628+"6.3.16")
			f.pdu(rfc1628+"6.2.1.2.3", gosnmp.ObjectIdentifier, ".1.3.6.1.4.1.99.1") // alarme du fabricant : inconnue
		}, avec(rfc, map[string]float64{"source": 5, "batterie_etat": 3, "sur_batterie_secondes": 95, "autonomie_secondes": 0, "entree_volts": 0, "alarme|alarme=ventilateur": 1})},
		"APC, coupure, batterie à changer": {onduleurAPC, func(f fauxNAS) {
			f.pdu(apc+"4.1.1.0", gosnmp.Integer, 3)
			f.pdu(apc+"2.1.2.0", gosnmp.TimeTicks, uint32(6100))
			f.pdu(apc+"2.2.4.0", gosnmp.Integer, 2)
		}, avec(deAPC, map[string]float64{"source": 5, "sur_batterie_secondes": 61, "alarme|alarme=batterie à changer": 1})},
		"valeurs impossibles": {onduleurRFC, func(f fauxNAS) {
			f.pdu(rfc1628+"2.4.0", gosnmp.Integer, -1)
			f.pdu(rfc1628+"2.3.0", gosnmp.Integer, 0) // sur secteur : pas connue
			f.pdu(rfc1628+"2.7.0", gosnmp.Integer, 2147483647)
			f.pdu(rfc1628+"9.6.0", gosnmp.Integer, 0)
			f.pdu(rfc1628+"4.4.1.5.1", gosnmp.OctetString, []byte("99"))
		}, avec(rfc, map[string]float64{"charge_pct": 22}, "batterie_pct", "autonomie_secondes", "batterie_celsius", "watts_max")},
	} {
		t.Run(nom, func(t *testing.T) {
			f := c.base()
			c.changer(f)
			p, err := lireOnduleur(t, f)
			if err != nil {
				t.Fatal(err)
			}
			if len(p) != len(c.veut) {
				t.Errorf("%d séries, %d attendues : %v", len(p), len(c.veut), p)
			}
			for k, v := range c.veut {
				if got, ok := p[mirUPS+k]; !ok || got < v-0.001 || got > v+0.001 {
					t.Errorf("%s = %v (présent %v), %v attendu", k, got, ok, v)
				}
			}
		})
	}
	// Pas un onduleur, ou muet : une erreur, jamais une série.
	for nom, src := range map[string]Source{"NAS": nasSimule(), "vide": fauxNAS{}, "en panne": sourceEnPanne{}} {
		if p, err := lireOnduleur(t, src); err == nil || len(p) != 0 {
			t.Errorf("%s : %v, %v", nom, p, err)
		}
	}
}

// Contre un vrai snmpd qui répond comme un onduleur : MIRADOR_SNMPD_UPS donne
// son adresse (réglages dans SPEC § 437).
func TestOnduleurReel(t *testing.T) {
	adresse := os.Getenv("MIRADOR_SNMPD_UPS")
	if adresse == "" {
		t.Skip("MIRADOR_SNMPD_UPS non défini : pas de snmpd de test")
	}
	avant := controleLAN
	controleLAN = func(string, string, syscall.RawConn) error { return nil } // boucle locale du test
	t.Cleanup(func() { controleLAN = avant })
	for _, version := range []string{"1", "2c"} {
		src, fermer, err := OuvrirReseau(config.CibleSNMP{Machine: "ups", Adresse: adresse, Prereglage: "onduleur", Version: version, Communaute: "lecture-test"})
		if err != nil {
			t.Fatal(err)
		}
		p, err := lireOnduleur(t, src)
		fermer()
		if err != nil || p[mirUPS+"source"] != 5 || p[mirUPS+"autonomie_secondes"] != 1860 || p[mirUPS+"watts"] != 300 || p[mirUPS+"entree_volts"] != 0 || p[mirUPS+"alarme|alarme=batterie à changer"] != 1 {
			t.Errorf("v%s : %v %v", version, p, err)
		}
	}
}
