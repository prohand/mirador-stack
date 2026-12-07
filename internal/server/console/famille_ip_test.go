// SPDX-License-Identifier: GPL-3.0-or-later

package console

import "testing"

// TestFamilleIP : l'étiquette affichée à côté de « Dernière adresse vue »
// (SPEC § 154).
func TestFamilleIP(t *testing.T) {
	cas := map[string]string{
		"45.147.98.154":               "IPv4",
		"2a09:6383:0:2:45:147:98:154": "IPv6", // fin qui ressemble à une IPv4
		"::ffff:192.0.2.1":            "IPv4", // IPv4 écrite dans une IPv6
		"2001:db8::1":                 "IPv6",
		" 203.0.113.7 ":               "IPv4",
		"":                            "",
		"pas une adresse":             "",
	}
	for entree, attendu := range cas {
		if obtenu := familleIP(entree); obtenu != attendu {
			t.Errorf("familleIP(%q) = %q, attendu %q", entree, obtenu, attendu)
		}
	}
}
