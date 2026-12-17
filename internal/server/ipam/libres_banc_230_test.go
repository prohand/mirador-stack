// SPDX-License-Identifier: GPL-3.0-or-later

package ipam

import (
	"net/netip"
	"testing"
)

// BenchmarkPremieresLibres8 : un /8 presque vide (SPEC § 230.3).
func BenchmarkPremieresLibres8(b *testing.B) {
	p := netip.MustParsePrefix("10.0.0.0/8")
	m := map[netip.Addr]bool{netip.MustParseAddr("10.0.0.1"): true, netip.MustParseAddr("10.0.0.2"): true}
	for range b.N {
		premieresLibres(p, m)
	}
}
