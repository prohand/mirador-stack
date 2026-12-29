// SPDX-License-Identifier: GPL-3.0-or-later

package sauvegarde

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/flotte"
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

// Versions importées de GitHub : hors de l'archive (SPEC § 518) ; publiées à la
// main ou sans ligne en base : gardées.
func TestVersionsGitHubHorsArchive(t *testing.T) {
	src := preparer(t)
	for version, par := range map[string]string{"1.0.0": "admin", "1.1.0": flotte.ParGitHub("admin", "moi/mirador")} {
		if _, err := src.DB.Exec(`INSERT INTO versions_binaires(produit, version, architecture, sha256, taille, signature, publiee_le, publiee_par)
			VALUES ('mirador-agent', ?, 'amd64', 'x', 7, 's', 1, ?)`, version, par); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(src.Dossier, "versions", "mirador-agent-1.1.0-linux-amd64"), []byte("binaire"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, man, err := Sauvegarder(ctx, src, Options{Cle: cle, Maintenant: func() time.Time { return t0 }})
	if err != nil {
		t.Fatal(err)
	}
	var l []string
	for _, e := range man.Fichiers {
		if n, ok := strings.CutPrefix(e.Chemin, "versions/"); ok {
			l = append(l, n)
		}
	}
	if len(l) != 1 || l[0] != "mirador-agent-1.0.0-linux-amd64" {
		t.Errorf("versions dans l'archive : %v", l)
	}
}
