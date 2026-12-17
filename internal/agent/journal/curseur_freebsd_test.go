// SPDX-License-Identifier: GPL-3.0-or-later

//go:build freebsd

package journal

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

// Revue du 16/12, SPEC § 230.3 : une position dont l'écriture a échoué
// est réessayée (à l'arrêt au plus tard).
func TestCurseurReessayeApresEchec(t *testing.T) {
	dossier := filepath.Join(t.TempDir(), "pas-encore-cree")
	chemin := filepath.Join(dossier, "curseur")
	l := NewLecteur(Options{FichierCurseur: chemin, Commande: filepath.Join(t.TempDir(), "messages"),
		Journal: slog.New(slog.NewTextHandler(io.Discard, nil))})
	l.mu.Lock()
	l.curseur = "ino=12;pos=345"
	l.mu.Unlock()
	l.EnregistrerCurseur(true) // dossier absent : échec
	if err := os.MkdirAll(dossier, 0o700); err != nil {
		t.Fatal(err)
	}
	l.EnregistrerCurseur(true)
	if brut, err := os.ReadFile(chemin); err != nil || string(brut) != "ino=12;pos=345\n" {
		t.Fatalf("position non réessayée : %q %v", brut, err)
	}
}
