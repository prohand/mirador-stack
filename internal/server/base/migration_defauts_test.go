// SPDX-License-Identifier: GPL-3.0-or-later

package base

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Migration 0049 (SPEC § 167) : base neuve, rien d'écrit (nouveaux défauts) ;
// installation en service (au moins un compte), anciens défauts figés en
// base, réglages déjà enregistrés intacts, assistant marqué comme fait.
func TestMigrationDefautsNeutres(t *testing.T) {
	ctx := context.Background()
	db, err := Ouvrir(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := Migrer(ctx, db, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	compter := func() int {
		var n int
		_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM reglages WHERE cle IN ('interface', 'maj_fenetre', 'assistant')`).Scan(&n)
		return n
	}
	if n := compter(); n != 0 {
		t.Fatalf("base neuve : %d réglages écrits, aucun attendu", n)
	}

	// Installation en service : un compte, une fenêtre déjà réglée.
	if _, err := db.ExecContext(ctx, `INSERT INTO utilisateurs(nom, role, mot_de_passe, cree_le) VALUES ('admin', 'admin', 'x', 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le) VALUES ('maj_fenetre', '{"active":true,"debut":"01:00","fin":"04:00","fuseau":"Asia/Tokyo"}', 1)`); err != nil {
		t.Fatal(err)
	}
	sqlMig, err := os.ReadFile(filepath.Join("migrations", "0049_defauts_neutres.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, string(sqlMig)); err != nil {
		t.Fatal(err)
	}
	lire := func(cle string) string {
		var v string
		_ = db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cle).Scan(&v)
		return v
	}
	if v := lire("interface"); v != `{"fuseau":"Europe/Paris","theme":"auto","debug_jusqua":0,"geoip":true,"pays_carte":"FR","menu":"gauche","menu_replie":false}` {
		t.Errorf("interface : %s", v)
	}
	if v := lire("maj_fenetre"); v != `{"active":true,"debut":"01:00","fin":"04:00","fuseau":"Asia/Tokyo"}` {
		t.Errorf("fenêtre déjà réglée modifiée : %s", v)
	}
	if v := lire("assistant"); v != `{"fait":true}` {
		t.Errorf("assistant : %s", v)
	}
}
