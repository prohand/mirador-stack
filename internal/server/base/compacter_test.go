// SPDX-License-Identifier: GPL-3.0-or-later

package base

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

// baseTrouee : 40 Mo écrits, puis seules les « garde » premières lignes gardées.
func baseTrouee(t *testing.T, garde int) (*sql.DB, string) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "x.db")
	db, err := Ouvrir(f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, s := range []string{`CREATE TABLE a(i INTEGER PRIMARY KEY, x TEXT)`, `CREATE INDEX ax ON a(x)`,
		`WITH RECURSIVE k(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM k WHERE i < 20000) INSERT INTO a SELECT i, hex(randomblob(400)) FROM k`} {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`DELETE FROM a WHERE i > ?`, garde); err != nil {
		t.Fatal(err)
	}
	return db, f
}

func tailleDe(t *testing.T, f string) int64 {
	t.Helper()
	i, err := os.Stat(f)
	if err != nil {
		t.Fatal(err)
	}
	return i.Size()
}

func TestCompacter(t *testing.T) {
	db, f := baseTrouee(t, 2000)
	avant := tailleDe(t, f)
	libre := placeLibre
	placeLibre = func(string) (uint64, error) { return margePlace, nil }
	_, err := Compacter(t.Context(), db, f)
	placeLibre = libre
	if err == nil || tailleDe(t, f) != avant {
		t.Fatalf("disque trop plein : %v", err)
	}
	// Arrêt demandé : rien ne bouge.
	fini, fin := context.WithCancel(t.Context())
	fin()
	if _, err := Compacter(fini, db, f); err == nil {
		t.Error("arrêt ignoré")
	}
	n, err := Compacter(t.Context(), db, f)
	apres := tailleDe(t, f)
	if err != nil || n < 20<<20 || apres > avant/5 || avant-apres != n {
		t.Fatalf("%d rendus, %d → %d (%v)", n, avant, apres, err)
	}
	if w := tailleDe(t, f+"-wal"); w != 0 {
		t.Errorf("journal : %d", w)
	}
	var lignes, magasin int
	var etat string
	_ = db.QueryRow(`SELECT count(*) FROM a`).Scan(&lignes)
	_ = db.QueryRow(`PRAGMA temp_store`).Scan(&magasin)
	_ = db.QueryRow(`PRAGMA integrity_check`).Scan(&etat)
	if lignes != 2000 || magasin != 2 || etat != "ok" {
		t.Errorf("%d lignes, temp_store %d, contrôle %q", lignes, magasin, etat)
	}
	if n, err := Compacter(t.Context(), db, f); n != 0 || err != nil {
		t.Errorf("deuxième passage : %d (%v)", n, err)
	}
}

// Moins d'un quart de vide : laissée telle quelle.
func TestCompacterPeuVide(t *testing.T) {
	db, f := baseTrouee(t, 17500)
	if n, err := Compacter(t.Context(), db, f); n != 0 || err != nil {
		t.Errorf("%d (%v)", n, err)
	}
}

// Après une grosse écriture, le journal ne garde pas sa taille.
func TestLimiteWAL(t *testing.T) {
	db, f := baseTrouee(t, 2000)
	if w := tailleDe(t, f+"-wal"); w < limiteWAL {
		t.Fatalf("essai trop petit : %d", w)
	}
	for range 3 {
		if _, err := db.Exec(`UPDATE a SET x = 'b' WHERE i = 1`); err != nil {
			t.Fatal(err)
		}
		_, _ = db.Exec(`PRAGMA wal_checkpoint(PASSIVE)`)
	}
	if w := tailleDe(t, f+"-wal"); w > limiteWAL+(1<<20) {
		t.Errorf("journal encore à %d Mo", w>>20)
	}
}
