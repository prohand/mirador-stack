// SPDX-License-Identifier: GPL-3.0-or-later

package sauvegarde

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// BenchmarkRelire : archive de 300 Mo (base petite, logs déjà compressés).
func BenchmarkRelire(b *testing.B) {
	d := b.TempDir()
	chemin := filepath.Join(d, "a.sauvegarde")
	f, err := os.Create(chemin) // #nosec G304 -- dossier du test
	if err != nil {
		b.Fatal(err)
	}
	a, err := nouvelleArchive(f, cle, Manifeste{Date: t0})
	if err != nil {
		b.Fatal(err)
	}
	gros := filepath.Join(d, "gros")
	alea := make([]byte, 100<<20)
	_, _ = rand.Read(alea)
	if err := os.WriteFile(gros, alea, 0o600); err != nil {
		b.Fatal(err)
	}
	for _, n := range []string{"logs/1", "logs/2", "logs/3"} {
		if err := a.ajouterFichier(n, gros); err != nil {
			b.Fatal(err)
		}
	}
	if err := a.fermer(); err != nil {
		b.Fatal(err)
	}
	_ = f.Close()
	b.ReportAllocs()
	debut := time.Now()
	for b.Loop() {
		if err := Relire(ctx, chemin, cle, d); err == nil || err.Error() != "base absente de l'archive" {
			b.Fatal(err)
		}
	}
	b.ReportMetric(300*float64(b.N)/time.Since(debut).Seconds(), "Mo/s")
}
