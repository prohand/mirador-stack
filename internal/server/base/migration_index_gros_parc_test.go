// SPDX-License-Identifier: GPL-3.0-or-later

package base

import (
	"context"
	"path/filepath"
	"testing"
)

// Migration 0094 (SPEC § 625) : des étiquettes illisibles n'empêchent pas le
// serveur de démarrer, et les lignes restent comme elles étaient.
func TestMigrationIndexGrosParc(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	db, err := Ouvrir(filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := migrerJusqua(ctx, db, dir, 93); err != nil {
		t.Fatal(err)
	}
	for _, etq := range []string{`{"instance":"web1","sonde":"site"}`, `{"host":"nas"}`, `{"instance":`, ``} {
		if _, err := db.ExecContext(ctx, `INSERT INTO alertes(regle, etiquettes, gravite, etat, debut) VALUES ('R', ?, 'warning', 'resolue', 1)`, etq); err != nil {
			t.Fatal(err)
		}
	}
	copie, err := Migrer(ctx, db, dir)
	if err != nil {
		t.Fatal(err)
	}
	var liste string
	if err := db.QueryRowContext(ctx, `SELECT group_concat(etiquettes, '|') FROM (SELECT etiquettes FROM alertes ORDER BY id)`).Scan(&liste); err != nil || liste != `{"instance":"web1","sonde":"site"}|{"host":"nas"}|{}|{}` {
		t.Errorf("étiquettes : %s (%v)", liste, err)
	}
	// Retour en arrière : la copie faite juste avant est celle de la 0093,
	// sans les index, avec toutes ses lignes.
	avant, err := Ouvrir(copie)
	if err != nil {
		t.Fatal(err)
	}
	defer avant.Close()
	var version, n, index int
	if err := avant.QueryRowContext(ctx, `SELECT (SELECT MAX(version) FROM schema_version), (SELECT COUNT(*) FROM alertes),
		(SELECT COUNT(*) FROM sqlite_master WHERE name = 'alertes_machine')`).Scan(&version, &n, &index); err != nil || version != 93 || n != 4 || index != 0 {
		t.Errorf("copie d'avant : version %d, %d alertes, %d index (%v)", version, n, index, err)
	}
}
