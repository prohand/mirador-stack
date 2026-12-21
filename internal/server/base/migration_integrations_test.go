// SPDX-License-Identifier: GPL-3.0-or-later

package base

import (
	"context"
	"path/filepath"
	"testing"
)

// Migration 0069 (SPEC § 259.4) : les cartes cachées pour tout le monde
// (réglage commun) passent à chaque administrateur ; un compte lecture
// n'en reçoit pas ; l'ancien réglage disparaît.
func TestMigrationIntegrationsCachees(t *testing.T) {
	ctx := context.Background()
	db, err := Ouvrir(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := migrerJusqua(ctx, db, t.TempDir(), 68); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO utilisateurs(nom, role, mot_de_passe, cree_le) VALUES ('admin', 'admin', 'x', 1)`,
		`INSERT INTO utilisateurs(nom, role, mot_de_passe, cree_le) VALUES ('lea', 'lecture', 'x', 1)`,
		`INSERT INTO reglages(cle, valeur, modifie_le) VALUES ('integrations_masquees', '["canal-ntfy"]', 1)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Migrer(ctx, db, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	lire := func(nom string) string {
		var s string
		if err := db.QueryRowContext(ctx, `SELECT integrations_cachees FROM utilisateurs WHERE nom = ?`, nom).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if a, l := lire("admin"), lire("lea"); a != `["canal-ntfy"]` || l != "" {
		t.Errorf("après migration : admin %q, lea %q", a, l)
	}
	var n int
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM reglages WHERE cle = 'integrations_masquees'`).Scan(&n)
	if n != 0 {
		t.Error("l'ancien réglage commun est resté")
	}
}
