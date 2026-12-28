// SPDX-License-Identifier: GPL-3.0-or-later

package leazone

import (
	"fmt"
	"testing"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
)

// Place dans les plages (SPEC § 409) : hors plage pas compté, deux plages du
// même réseau additionnées, chevauchement et plage à l'envers écartés.
func TestPlages(t *testing.T) {
	etendues := []Etendue{
		{ID: "a", Nom: "Postes", Reseau: "192.0.2.0/24", Debut: "192.0.2.10", Fin: "192.0.2.12"},
		{ID: "b", Nom: "Postes 2", Reseau: "192.0.2.0/24", Debut: "192.0.2.20", Fin: "192.0.2.21"},
		{ID: "c", Nom: "Double", Reseau: "192.0.2.0/24", Debut: "192.0.2.12", Fin: "192.0.2.40"},
		{ID: "d", Nom: "Envers", Reseau: "198.51.100.0/24", Debut: "198.51.100.9", Fin: "198.51.100.1"},
		{ID: "e", Nom: "Ailleurs", Reseau: "198.51.100.0/24", Debut: "10.0.0.1", Fin: "10.0.0.9"},
		{ID: "f", Nom: "Six", Reseau: "2001:db8::/64", Debut: "2001:db8::1", Fin: "2001:db8::9"},
	}
	var baux []Bail
	for i, ip := range []string{"192.0.2.10", "192.0.2.12", "192.0.2.12", "192.0.2.21", "192.0.2.13", "2001:db8::2"} {
		baux = append(baux, Bail{IP: ip, MAC: fmt.Sprintf("02:00:00:00:00:%02x", i+1)})
	}
	b := metrics.NewBatch(16, nil)
	b.Reset(0)
	Ajouter(b, etendues, baux)
	p := points(b)
	if p[seriePlage+"|reseau=192.0.2.0/24|nom=Postes"] != 5 || p[seriePrise+"|reseau=192.0.2.0/24|nom=Postes"] != 3 {
		t.Errorf("%v", p)
	}
	n := 0
	for i := range b.Samples[:b.Len()] {
		if b.Samples[i].Name == seriePlage {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d plages comptées", n)
	}
}

// Adresses du serveur sur ses VLAN : elles ne seront pas « inconnues ».
func TestAdressesServeur(t *testing.T) {
	b := metrics.NewBatch(16, nil)
	b.Reset(0)
	AjouterVLANs(b, []VLAN{{Numero: 20, Interfaces: InterfacesVLAN{{Adresses: AdressesVLAN{"192.0.2.2/24", "192.0.2.3/32", "192.0.2.2/24", "fe80::1/64", "2001:db8::2/64", "0.0.0.0/0"}}}}})
	p := points(b)
	if p[serieAdresseServeur+"|serveur=192.0.2.2"] != 1 || p[serieAdresseServeur+"|serveur=192.0.2.3"] != 1 {
		t.Errorf("%v", p)
	}
	for k := range p {
		if k == serieAdresseServeur+"|serveur=0.0.0.0" || k == serieAdresseServeur+"|serveur=2001:db8::2" {
			t.Errorf("%s en trop", k)
		}
	}
}

// SPEC § 468 : Leazone sans VLAN, et l'adresse que le collecteur interroge.
func TestAdressesServeurSansVLAN(t *testing.T) {
	b := metrics.NewBatch(16, nil)
	b.Reset(0)
	c := &Client{cfg: config.Leazone{Adresse: "https://192.168.1.9:8443"}}
	AjouterVLANs(b, []VLAN{{Interfaces: InterfacesVLAN{{Adresses: AdressesVLAN{"192.168.1.251/24", "192.168.1.9/24"}}}}}, c.adresseIP())
	p := points(b)
	if len(p) != 2 || p[serieAdresseServeur+"|serveur=192.168.1.251"] != 1 || p[serieAdresseServeur+"|serveur=192.168.1.9"] != 1 {
		t.Errorf("%v", p)
	}
	c.cfg.Adresse = "https://dhcp.maison.lan"
	if c.adresseIP().IsValid() {
		t.Error("un nom n'est pas une adresse")
	}
}
