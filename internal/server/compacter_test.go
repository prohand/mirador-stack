// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	srvconfig "mirador-stack/internal/server/config"
	"mirador-stack/internal/server/sauvegarde"
)

// Compaction de nuit (SPEC § 518) : à 4 h du fuseau des sauvegardes, toutes
// les bases, pas plus d'une fois par semaine chacune.
func TestCompacterBases(t *testing.T) {
	dir := t.TempDir()
	cfg := srvconfig.Defaut()
	cfg.EcouteAgents, cfg.EcouteInterface = portLibre(t), portLibre(t)
	cfg.Donnees, cfg.FichierCle = filepath.Join(dir, "donnees"), filepath.Join(dir, "cle")
	if err := os.WriteFile(cfg.FichierCle, []byte("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=\n"), 0o400); err != nil {
		t.Fatal(err)
	}
	s, err := Demarrer(t.Context(), cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Arreter()
	if l, _ := filepath.Glob(filepath.Join(cfg.Donnees, "*.db")); len(l) != len(s.bases()) {
		t.Errorf("%d bases connues, sur le disque : %v", len(s.bases()), l)
	}
	db := s.bases()["flux.db"]
	trouer := func() {
		t.Helper()
		for _, x := range []string{`CREATE TABLE IF NOT EXISTS essai(x TEXT)`,
			`WITH RECURSIVE k(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM k WHERE i < 30000) INSERT INTO essai SELECT hex(randomblob(500)) FROM k`, `DELETE FROM essai`} {
			if _, err := db.Exec(x); err != nil {
				t.Fatal(err)
			}
		}
	}
	vides := func() (n int) {
		_ = db.QueryRow(`PRAGMA freelist_count`).Scan(&n)
		return n
	}
	r, err := sauvegarde.LireReglages(t.Context(), s.db)
	if err != nil {
		t.Fatal(err)
	}
	quatre := time.Date(2026, 12, 29, 4, 10, 0, 0, r.Lieu())
	faites := map[string]time.Time{}
	trouer()
	s.compacterBases(t.Context(), quatre.Add(2*time.Hour), faites)
	if vides() == 0 {
		t.Fatal("compactée hors de l'heure")
	}
	s.compacterBases(t.Context(), quatre, faites)
	if n := vides(); n > 100 || faites["flux.db"].IsZero() {
		t.Fatalf("pas compactée : %d pages vides", n)
	}
	trouer()
	s.compacterBases(t.Context(), quatre.AddDate(0, 0, 3), faites)
	if vides() < 1000 {
		t.Error("compactée deux fois dans la semaine")
	}
	s.compacterBases(t.Context(), quatre.AddDate(0, 0, 7), faites)
	if vides() > 100 {
		t.Error("pas compactée la semaine suivante")
	}
}
