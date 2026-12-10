// SPDX-License-Identifier: GPL-3.0-or-later

package base

import (
	"context"
	"path/filepath"
	"testing"
)

// Migration 0054 (SPEC § 182, revue de l'interface du 10/12) : sur une base
// existante (version 53, un compte avec son thème), les trois vues
// retenues arrivent vides ; rien d'autre ne change.
func TestMigrationVuesUtilisateur(t *testing.T) {
	ctx := context.Background()
	db, err := Ouvrir(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := migrerJusqua(ctx, db, t.TempDir(), 53); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO utilisateurs(nom, role, mot_de_passe, cree_le, theme, langue) VALUES ('admin', 'admin', 'x', 1, 'sombre', 'en')`); err != nil {
		t.Fatal(err)
	}
	copie, err := Migrer(ctx, db, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if copie == "" {
		t.Error("pas de copie avant migration d'une base existante")
	}
	if v, _ := Version(ctx, db); v < 54 {
		t.Fatalf("version %d après migration", v)
	}
	var theme, langue, periode, accueil, conteneurs string
	if err := db.QueryRowContext(ctx, `SELECT theme, langue, periode, vue_accueil, vue_conteneurs FROM utilisateurs WHERE nom = 'admin'`).
		Scan(&theme, &langue, &periode, &accueil, &conteneurs); err != nil {
		t.Fatal(err)
	}
	if theme != "sombre" || langue != "en" || periode != "" || accueil != "" || conteneurs != "" {
		t.Errorf("après migration : %q %q %q %q %q", theme, langue, periode, accueil, conteneurs)
	}
}
