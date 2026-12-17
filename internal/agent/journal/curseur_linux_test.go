// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows && !freebsd

package journal

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

// Revue du 16/12, SPEC § 230.3 : une position dont l'écriture a échoué
// est réessayée (à l'arrêt au plus tard). Avant, elle était retenue comme
// écrite dès le premier essai et plus jamais écrite.
func TestCurseurReessayeApresEchec(t *testing.T) {
	dossier := filepath.Join(t.TempDir(), "pas-encore-cree")
	chemin := filepath.Join(dossier, "curseur")
	l := NewLecteur(Options{FichierCurseur: chemin, Journal: slog.New(slog.NewTextHandler(io.Discard, nil))})
	l.mu.Lock()
	l.curseur = "s=0123456789abcdef;i=1"
	l.mu.Unlock()
	l.EnregistrerCurseur(true) // dossier absent : échec
	if err := os.MkdirAll(dossier, 0o700); err != nil {
		t.Fatal(err)
	}
	l.EnregistrerCurseur(true) // arrêt de l'agent : doit l'écrire
	brut, err := os.ReadFile(chemin)
	if err != nil || string(brut) != "s=0123456789abcdef;i=1\n" {
		t.Fatalf("position non réessayée : %q %v", brut, err)
	}
}
