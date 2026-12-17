// SPDX-License-Identifier: GPL-3.0-or-later

package traficweb

import (
	"reflect"
	"testing"

	"mirador-stack/internal/protocole"
)

// SPEC § 230.2 : réglage des adresses appliqué par le serveur.
func TestComptesSelon(t *testing.T) {
	l := []protocole.DirectCompte{{Nom: "203.0.113.9", N: 5}, {Nom: "203.0.113.20", N: 3, E4xx: 1},
		{Nom: "2001:db8:1:2::5", N: 2}, {Nom: "pas-une-adresse", N: 1}}
	got := ComptesSelon(AdressesMasquees, l)
	want := []protocole.DirectCompte{{Nom: "203.0.113.x", N: 8, E4xx: 1}, {Nom: "2001:db8:1::/48", N: 2}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("masquées : %+v", got)
	}
	if got := ComptesSelon(AdressesAucune, l); len(got) != 0 {
		t.Errorf("aucune : %+v", got)
	}
	if got := ComptesSelon(AdressesEntieres, l); len(got) != 4 {
		t.Errorf("entières : %+v", got)
	}
	if ClientSelon(AdressesMasquees, "203.0.113.x") != "203.0.113.x" || ClientSelon(AdressesAucune, "203.0.113.9") != "" {
		t.Error("ClientSelon")
	}
}
