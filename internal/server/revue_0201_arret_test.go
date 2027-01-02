// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"mirador-stack/internal/server/config"
)

// À l'arrêt, toutes les bases sont fermées : SQLite range alors son journal
// (« -wal ») dans le fichier principal et le supprime.
func TestArretFermeToutesLesBases(t *testing.T) {
	dir := t.TempDir()
	cle := filepath.Join(dir, "cle")
	if err := os.WriteFile(cle, []byte("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=\n"), 0o400); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaut()
	cfg.Donnees, cfg.FichierCle = filepath.Join(dir, "donnees"), cle
	cfg.EcouteAgents, cfg.EcouteInterface = portLibre(t), portLibre(t)
	s, err := Demarrer(t.Context(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	avant, _ := filepath.Glob(filepath.Join(cfg.Donnees, "*.db-wal"))
	s.Arreter()
	apres, _ := filepath.Glob(filepath.Join(cfg.Donnees, "*.db-wal"))
	if len(avant) == 0 || len(apres) != 0 {
		t.Errorf("journaux ouverts : %q pendant la marche, %q après l'arrêt", avant, apres)
	}
}
