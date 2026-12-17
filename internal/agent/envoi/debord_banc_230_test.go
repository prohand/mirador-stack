// SPDX-License-Identifier: GPL-3.0-or-later

package envoi

import (
	"testing"
	"time"
)

// Coût d'un lot de 64 Kio mis sur disque (serveur injoignable, un lot
// toutes les 10 s) : écriture atomique avec fsync (revue du 16/12).
func BenchmarkDebordEcrire(b *testing.B) {
	d, err := OuvrirDebord(b.TempDir(), 1<<40, 1<<20)
	if err != nil {
		b.Fatal(err)
	}
	lot := make([]byte, 64<<10)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, _, err := d.ecrire(lot, time.Now().UnixMilli()); err != nil {
			b.Fatal(err)
		}
	}
}
