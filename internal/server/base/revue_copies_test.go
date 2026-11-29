// SPDX-License-Identifier: GPL-3.0-or-later

package base

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Revue du 29/11 (S5) : les copies « avant-migration-*.db » n'étaient
// jamais supprimées (une base entière par mise à jour). Après une
// migration réussie, seules les 3 plus récentes restent ; rien d'autre
// n'est touché.
func TestRevuePurgeCopiesMigration(t *testing.T) {
	db, dir := ouvrirTest(t)
	ctx := context.Background()
	migs, _ := lireMigrations()
	if len(migs) < 2 {
		t.Skip("une seule migration")
	}
	if _, err := migrerJusqua(ctx, db, dir, len(migs)-1); err != nil {
		t.Fatal(err)
	}
	sauvegardes := filepath.Join(dir, "sauvegardes")
	if err := os.MkdirAll(sauvegardes, 0o700); err != nil {
		t.Fatal(err)
	}
	// Anciennes copies (v9 avant v10 : l'ordre suit la date, pas le nom),
	// et des fichiers qui ne sont pas des copies de migration.
	anciennes := []string{"avant-migration-v10-20250101-000000.db", "avant-migration-v9-20250601-000000.db",
		"avant-migration-v11-20240101-000000.db", "avant-migration-v12-20251001-120000.db"}
	autres := []string{"mirador-20251001-120000.sauvegarde", "avant-migration-v1-abime.db", "notes.txt"}
	for _, n := range append(slices.Clone(anciennes), autres...) {
		if err := os.WriteFile(filepath.Join(sauvegardes, n), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	copie, err := Migrer(ctx, db, sauvegardes)
	if err != nil || copie == "" {
		t.Fatalf("migration : %q %v", copie, err)
	}
	entrees, _ := os.ReadDir(sauvegardes)
	var restes []string
	for _, e := range entrees {
		restes = append(restes, e.Name())
	}
	attendus := append([]string{filepath.Base(copie), "avant-migration-v12-20251001-120000.db", "avant-migration-v9-20250601-000000.db"}, autres...)
	slices.Sort(attendus)
	if !slices.Equal(restes, attendus) {
		t.Fatalf("restent %v\nattendus %v", restes, attendus)
	}
	// Dossier absent : rien à faire, pas d'erreur.
	if err := PurgerCopiesMigration(filepath.Join(dir, "absent"), 3); err != nil {
		t.Error(err)
	}
}
