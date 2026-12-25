// SPDX-License-Identifier: GPL-3.0-or-later

package console

import "testing"

// Règles de noms et d'adresses qui réunissent ou séparent deux appareils.
func TestRevue2512MemeNom(t *testing.T) {
	for _, x := range []struct {
		a, b string
		veut bool
	}{
		{"web", "WEB ", true}, {"web", "web.maison.fr", true}, {"nas.local", "nas.lan", true}, {"nas.local", "nas.maison.fr", true},
		{"Sw.salon", "Sw.bureau", false}, {"USW Flex 2.5G 5", "USW Flex 2.5G 8", false}, {"USW Flex 2", "USW Flex 2.5G 8", false},
		{"192.168.1.5", "192.168.1.6", false}, {"192.168.1.5", "192.168.1.5", true}, {"", "", false}, {"web", "web1", false},
	} {
		if memeNom(x.a, x.b) != x.veut || memeNom(x.b, x.a) != x.veut {
			t.Errorf("%q et %q : %v attendu", x.a, x.b, x.veut)
		}
	}
	n := nomsMachines{}
	for _, m := range []string{"Sw.salon", "Sw.bureau", "web.maison.fr"} {
		n.ajouter(m)
	}
	for nom, veut := range map[string]string{"sw.salon": "Sw.salon", "sw": "", "web": "web.maison.fr", "web.autre.fr": "", "": ""} {
		if m := n.trouver(nom); m != veut {
			t.Errorf("machine %q : %q, attendu %q", nom, m, veut)
		}
	}
	if !macsVoisines("00:11:32:00:00:0f", "00:11:32:00:00:10") || macsVoisines("00:11:32:00:00:0f", "00:11:32:00:00:30") || macsVoisines("00:11:32:00:00:0f", "00:11:33:00:00:0f") {
		t.Error("adresses voisines mal reconnues")
	}
}
