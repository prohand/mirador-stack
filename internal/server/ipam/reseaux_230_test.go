// SPDX-License-Identifier: GPL-3.0-or-later

package ipam

import (
	"net/netip"
	"testing"
)

// Revue du 16/12 (SPEC § 230.3) : un VPS seul avec un tunnel (10.8.0.1 sur
// wg0) n'est pas « sur le LAN » : le réseau public de son hébergeur n'est
// pas gardé. Une machine du LAN (IPv4 privée sur la même interface, ou
// aucune IPv4 publique) garde son /64.
func TestReseauxDeMemeInterface(t *testing.T) {
	vues := []vue{
		{ip: netip.MustParseAddr("203.0.113.10"), bits: 24, machine: "vps", iface: "eth0", source: SourceAgent},
		{ip: netip.MustParseAddr("2001:db8:aa::10"), bits: 64, machine: "vps", iface: "eth0", source: SourceAgent},
		{ip: netip.MustParseAddr("10.8.0.1"), bits: 24, machine: "vps", iface: "wg0", source: SourceAgent},
		{ip: netip.MustParseAddr("192.168.1.20"), bits: 24, machine: "gladys", iface: "ens18", source: SourceAgent},
		{ip: netip.MustParseAddr("2001:db8:bb::20"), bits: 64, machine: "gladys", iface: "ens18", source: SourceAgent},
		{ip: netip.MustParseAddr("2001:db8:cc::20"), bits: 64, machine: "gladys", iface: "ens19", source: SourceAgent},
	}
	gardes := map[string]bool{}
	for _, r := range reseauxDe(vues) {
		gardes[r.p.String()] = true
	}
	for p, attendu := range map[string]bool{
		"203.0.113.0/24": false, "2001:db8:aa::/64": false, // VPS seul
		"10.8.0.0/24": true, "192.168.1.0/24": true, "2001:db8:bb::/64": true,
		"2001:db8:cc::/64": true, // autre interface, machine sans IPv4 publique
	} {
		if gardes[p] != attendu {
			t.Errorf("%s gardé : %v, attendu %v", p, gardes[p], attendu)
		}
	}
}
