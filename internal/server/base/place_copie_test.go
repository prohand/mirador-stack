// SPDX-License-Identifier: GPL-3.0-or-later

package base

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Pas assez de place : la copie d'avant migration n'est pas commencée, le
// message le dit, et rien ne reste sur le disque (SPEC § 625).
func TestCopieSansPlace(t *testing.T) {
	dir := t.TempDir()
	db, err := Ouvrir(filepath.Join(dir, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := migrerJusqua(t.Context(), db, filepath.Join(dir, "copies"), 3); err != nil {
		t.Fatal(err)
	}
	vraie := placeLibre
	defer func() { placeLibre = vraie }()
	placeLibre = func(string) (uint64, error) { return 5 << 20, nil }
	_, err = Migrer(t.Context(), db, filepath.Join(dir, "copies"))
	if err == nil || !strings.Contains(err.Error(), "pas assez de place") {
		t.Fatalf("erreur : %v", err)
	}
	if v, _ := Version(t.Context(), db); v != 3 {
		t.Errorf("version %d : migration faite sans copie", v)
	}
	placeLibre = vraie
	if _, err := Migrer(t.Context(), db, filepath.Join(dir, "copies")); err != nil {
		t.Errorf("place revenue : %v", err)
	}
}

// Copie arrêtée en route : le morceau de fichier est retiré.
func TestCopieRateeRetiree(t *testing.T) {
	dir := t.TempDir()
	db, err := Ouvrir(filepath.Join(dir, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE gros(b BLOB); WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 64) INSERT INTO gros SELECT randomblob(1048576) FROM n`); err != nil {
		t.Fatal(err)
	}
	copies := filepath.Join(dir, "copies")
	ctx, arreter := context.WithCancel(t.Context())
	defer arreter()
	go func() { // arrêtée dès que le fichier existe
		for ctx.Err() == nil {
			if x, err := os.Stat(filepath.Join(copies, "avant.db"+suffixeCopie)); err == nil && x.Size() > 0 {
				arreter()
			}
		}
	}()
	if _, err = Copier(ctx, db, copies, "avant.db"); err == nil {
		t.Fatal("copie finie malgré l'arrêt")
	}
	if l, _ := filepath.Glob(filepath.Join(copies, "*")); len(l) != 0 {
		t.Errorf("restes : %v", l)
	}
}

// Mode exclusif (repli d'Ouvrir quand le disque est plein, SPEC § 625) : la
// base se lit et s'écrit sans fichier « -shm ». Le repli lui-même est essayé
// sur un vrai disque plein (voir PROGRES.md).
func TestOuvertureExclusive(t *testing.T) {
	chemin := filepath.Join(t.TempDir(), "mirador.db")
	db, err := Ouvrir(chemin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE x(a); INSERT INTO x VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	if Exclusive(t.Context(), db) {
		t.Error("ouverture normale dite exclusive")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if db, err = ouvrir(chemin, journalExclusif); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT a FROM x`).Scan(&n); err != nil || n != 1 || !Exclusive(t.Context(), db) {
		t.Errorf("lu %d (%v), exclusive %v", n, err, Exclusive(t.Context(), db))
	}
	if _, err := os.Stat(chemin + "-shm"); err == nil {
		t.Error("fichier « -shm » créé")
	}
}
