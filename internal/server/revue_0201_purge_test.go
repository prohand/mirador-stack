// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"path/filepath"
	"testing"
	"time"

	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/flotte"
)

// Revue du 02/01 : un ancien nom oublié redevient libre ; ce qui reste écrit
// dessous n'est pas montré avec la prochaine machine qui le prend.
func TestPurgeAncienNomGardeLaCoupure(t *testing.T) {
	dir := t.TempDir()
	db, err := base.Ouvrir(filepath.Join(dir, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := base.Migrer(t.Context(), db, dir); err != nil {
		t.Fatal(err)
	}
	m := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	vieux, recent := m.Add(-200*24*time.Hour).Unix(), m.Add(-time.Hour).Unix()
	if _, err := db.Exec(`INSERT INTO machines(id, nom, statut, cree_le) VALUES (1, 'pc1', 'approuvee', 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO noms_anciens(machine_id, nom, jusqu_a) VALUES (1, 'vieux', ?), (1, 'recent', ?)`, vieux, recent); err != nil {
		t.Fatal(err)
	}
	n, err := purgerTables(t.Context(), db, m, 180*24*time.Hour, 30*24*time.Hour)
	if err != nil || n != 1 {
		t.Errorf("lignes retirées : %d, attendu 1 (%v)", n, err)
	}
	c, err := flotte.CoupuresNoms(t.Context(), db)
	if err != nil || len(c) != 1 || c["vieux"] != vieux*1000 {
		t.Errorf("coupures : %v %v", c, err)
	}
}
