// SPDX-License-Identifier: GPL-3.0-or-later

package base

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Serveur tué pendant la copie d'avant migration, ou juste après : la relance
// démarre, sans moitié de copie ni copie de plus (SPEC § 625).
func TestCopieCoupeeAvantMigration(t *testing.T) {
	ctx, dossier := context.Background(), t.TempDir()
	db, err := Ouvrir(filepath.Join(dossier, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	sauvegardes := filepath.Join(dossier, "sauvegardes")
	if _, err := migrerJusqua(ctx, db, sauvegardes, 5); err != nil {
		t.Fatal(err)
	}
	ecrire := func(nom string) string {
		t.Helper()
		if err := os.MkdirAll(sauvegardes, 0o700); err != nil {
			t.Fatal(err)
		}
		c := filepath.Join(sauvegardes, nom)
		if err := os.WriteFile(c, []byte("moitié"), 0o600); err != nil {
			t.Fatal(err)
		}
		return c
	}
	date := time.Now().UTC().Format("20060102-150405")
	restes := []string{
		ecrire("avant-migration-v5-" + date + ".db"), // coupée par une ancienne version
		ecrire("avant-migration-v5-" + date + ".db-journal"),
		ecrire("avant-migration-v5-20270101-000000.db.tmp"),
		ecrire("avant-migration-v5-20270101-000000.db.tmp-journal"),
	}
	copie, err := migrerJusqua(ctx, db, sauvegardes, 6)
	if err != nil {
		t.Fatal(err)
	}
	if err := Controler(ctx, copie); err != nil {
		t.Fatal(err)
	}
	for _, r := range restes {
		if _, err := os.Stat(r); err == nil && r != copie {
			t.Errorf("reste d'une copie coupée : %s", r)
		}
	}
	// Coupé après la copie, avant la première migration.
	prete, err := Copier(ctx, db, sauvegardes, "avant-migration-v6-"+time.Now().UTC().Format("20060102-150405")+".db")
	if err != nil {
		t.Fatal(err)
	}
	if copie, err = migrerJusqua(ctx, db, sauvegardes, 7); err != nil || copie != prete {
		t.Fatalf("copie %q, erreur %v ; attendu : %q", copie, err, prete)
	}
	// Trop vieille : une nouvelle est faite.
	vieille := ecrire("avant-migration-v7-20260101-000000.db")
	if copie, err = Migrer(ctx, db, sauvegardes); err != nil || copie == vieille {
		t.Fatalf("copie %q, erreur %v", copie, err)
	}
}
