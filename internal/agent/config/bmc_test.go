// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"strings"
	"testing"
	"time"
)

func TestValiderBmc(t *testing.T) {
	connus := map[string]bool{"r740": true, "dl380": true}
	bon := Bmc{Machine: "r740", Protocole: ProtocoleRedfish, Adresse: "https://192.168.1.20", Utilisateur: "lecture", MotDePasse: "x"}
	ipmi := Bmc{Machine: "dl380", Protocole: ProtocoleIPMI, Adresse: "192.168.1.21", Utilisateur: "lecture", MotDePasse: "x"}
	if err := validerBmc([]Bmc{bon, ipmi}, connus); err != nil {
		t.Fatal(err)
	}
	mod := func(b Bmc, f func(*Bmc)) Bmc { f(&b); return b }
	for nom, b := range map[string]Bmc{
		"inconnu":          mod(bon, func(b *Bmc) { b.Machine = "autre" }),
		"http":             mod(bon, func(b *Bmc) { b.Adresse = "http://192.168.1.20" }),
		"chemin":           mod(bon, func(b *Bmc) { b.Adresse = "https://192.168.1.20/redfish" }),
		"identifiant URL":  mod(bon, func(b *Bmc) { b.Adresse = "https://a:b@192.168.1.20" }),
		"publique":         mod(bon, func(b *Bmc) { b.Adresse = "https://8.8.8.8" }),
		"empreinte":        mod(bon, func(b *Bmc) { b.Empreinte = "abc" }),
		"protocole":        mod(bon, func(b *Bmc) { b.Protocole = "ssh" }),
		"sans utilisateur": mod(bon, func(b *Bmc) { b.Utilisateur = "" }),
		"contrôle":         mod(bon, func(b *Bmc) { b.MotDePasse = "a\nb" }),
		"intervalle":       mod(bon, func(b *Bmc) { b.Intervalle = Duree(20 * time.Second) }),
		"ipmi nom":         mod(ipmi, func(b *Bmc) { b.Adresse = "idrac.lan" }),
		"ipmi publique":    mod(ipmi, func(b *Bmc) { b.Adresse = "1.1.1.1" }),
		"ipmi empreinte":   mod(ipmi, func(b *Bmc) { b.Empreinte = strings.Repeat("a", 64) }),
		"ipmi long":        mod(ipmi, func(b *Bmc) { b.MotDePasse = strings.Repeat("a", 21) }),
	} {
		err := validerBmc([]Bmc{b}, connus)
		if err == nil {
			t.Errorf("%s : accepté", nom)
		} else if b.MotDePasse != "x" && strings.Contains(err.Error(), b.MotDePasse) {
			t.Errorf("%s : mot de passe recopié dans l'erreur", nom)
		}
	}
	if err := validerBmc([]Bmc{bon, bon}, connus); err == nil {
		t.Error("deux cartes pour un équipement acceptées")
	}
	// Mot de passe encore chiffré : accepté (déchiffré à l'envoi).
	if err := validerBmc([]Bmc{mod(ipmi, func(b *Bmc) { b.MotDePasse = PrefixeSecretChiffre + strings.Repeat("A", 60) })}, connus); err != nil {
		t.Error(err)
	}
	if p := PortBmc(mod(ipmi, func(b *Bmc) { b.Adresse = "192.168.1.21:6230" })); p != "6230" {
		t.Errorf("port %s", p)
	}
	if p := PortBmc(mod(bon, func(b *Bmc) { b.Adresse = "https://192.168.1.20:8443" })); p != "8443" {
		t.Errorf("port %s", p)
	}
	if p := PortBmc(bon); p != "443" {
		t.Errorf("port %s", p)
	}
}
