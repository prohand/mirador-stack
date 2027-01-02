// SPDX-License-Identifier: GPL-3.0-or-later

package ipam

import (
	"net/netip"
	"testing"
)

// Sous-réseaux imbriqués : « À regarder » ouvrait le plus grand.
func TestARegarderSousReseauLePlusPrecis(t *testing.T) {
	ip := netip.MustParseAddr("10.0.0.5")
	d := &Donnees{
		reseaux:  []Reseau{{Prefixe: netip.MustParsePrefix("10.0.0.0/8")}, {Prefixe: netip.MustParsePrefix("10.0.0.0/24")}},
		adresses: []Adresse{{IP: ip, Conflit: true}, {IP: netip.MustParseAddr("192.0.2.1"), Conflit: true}},
	}
	s := d.ARegarder()
	if len(s) != 2 || s[0].Lien != "10.0.0.0/24" || s[1].Lien != "" {
		t.Errorf("signaux : %+v", s)
	}
}
