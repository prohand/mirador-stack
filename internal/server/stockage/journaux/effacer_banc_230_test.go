// SPDX-License-Identifier: GPL-3.0-or-later

package journaux

import (
	"testing"
	"time"
)

// BenchmarkEffacerAbsente : une passe d'effacement sur des segments où la
// machine n'a aucune ligne (cas courant : machine supprimée, logs déjà
// partis). SPEC § 230 : seuls les en-têtes de blocs sont lus.
func BenchmarkEffacerAbsente(b *testing.B) {
	dossier := b.TempDir()
	h := nouvelleHorloge(t0.Add(3 * time.Hour))
	m := ouvrir(b, dossier, h, 8<<10)
	defer m.Fermer()
	remplir(b, m, 20000)
	if err := m.Vider(); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		m.fin.Add(1)
		m.reecrire("absente", t0.Add(3*time.Hour).UnixMilli())
	}
}
