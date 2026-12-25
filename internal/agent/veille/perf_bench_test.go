// SPDX-License-Identifier: GPL-3.0-or-later

package veille

import (
	"testing"

	"mirador-stack/internal/agent/collect"
)

// BenchmarkLireOOM : relecture de /proc/vmstat toutes les 2 s.
func BenchmarkLireOOM(b *testing.B) {
	l := collect.NouveauCompteurOOM("/proc", "/sys", false)
	b.ReportAllocs()
	for b.Loop() {
		if _, ok := l.Lire(); !ok {
			b.Fatal("oom_kill absent")
		}
	}
}
