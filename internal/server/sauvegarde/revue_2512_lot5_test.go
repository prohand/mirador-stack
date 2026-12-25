// SPDX-License-Identifier: GPL-3.0-or-later

package sauvegarde

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// N° 72 : fichier temporaire d'une publication interrompue ou en cours :
// pas dans l'archive.
func TestRevue2512TemporaireHorsArchive(t *testing.T) {
	src := preparer(t)
	if err := os.WriteFile(filepath.Join(src.Dossier, "versions", ".mirador-agent-1.0.1-linux-amd64.tmp-123"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, man, err := Sauvegarder(ctx, src, Options{Cle: cle, Maintenant: func() time.Time { return t0 }})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range man.Fichiers {
		if strings.Contains(e.Chemin, ".tmp-") {
			t.Errorf("%s dans l'archive", e.Chemin)
		}
		if strings.HasPrefix(e.Chemin, "versions/") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d versions dans l'archive", n)
	}
}
