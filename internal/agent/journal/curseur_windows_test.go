// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package journal

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Revue du 16/12, SPEC § 230.3 : des positions dont l'écriture a échoué
// sont réessayées (à l'arrêt au plus tard).
func TestCurseurReessayeApresEchec(t *testing.T) {
	dossier := filepath.Join(t.TempDir(), "pas-encore-cree")
	chemin := filepath.Join(dossier, "curseur")
	l := NewLecteur(Options{FichierCurseur: chemin, Journal: slog.New(slog.NewTextHandler(io.Discard, nil))})
	l.fixer("System", 42)
	l.EnregistrerCurseur(true) // dossier absent : échec
	if err := os.MkdirAll(dossier, 0o700); err != nil {
		t.Fatal(err)
	}
	l.EnregistrerCurseur(true)
	if brut, err := os.ReadFile(chemin); err != nil || !strings.Contains(string(brut), "42") {
		t.Fatalf("positions non réessayées : %q %v", brut, err)
	}
}
