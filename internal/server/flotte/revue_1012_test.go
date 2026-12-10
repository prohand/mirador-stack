// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"strconv"
	"testing"

	"mirador-stack/internal/server/modeles"
)

// SPEC § 181 (revue du 10/12) : une machine supprimée emporte sa
// configuration d'agent, ses modèles et ses pannes ; la machine créée
// ensuite prend un numéro neuf et n'hérite de rien.
func TestSupprimerSansHeritage(t *testing.T) {
	b := nouveauBanc(t)
	if _, err := TokenManuel(ctx, b.db, "ancienne", "admin", t0); err != nil {
		t.Fatal(err)
	}
	id, err := IDMachine(ctx, b.db, "ancienne")
	if err != nil {
		t.Fatal(err)
	}
	portee := "machine:" + strconv.FormatInt(id, 10)
	if err := DefinirConfig(ctx, b.db, portee, []byte(`{"intervalle":"30s"}`), "admin", t0); err != nil {
		t.Fatal(err)
	}
	if err := modeles.Definir(ctx, b.db, portee, modeles.Tous()[0].Nom, modeles.EtatActif, nil, nil, "admin", t0); err != nil {
		t.Fatal(err)
	}
	if _, err := b.db.Exec(`INSERT INTO pannes(machine_id, le, type) VALUES (?, 1, 'oom')`, id); err != nil {
		t.Fatal(err)
	}
	if err := Supprimer(ctx, b.db, "ancienne", "admin", t0); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := b.db.QueryRow(`SELECT (SELECT count(*) FROM reglages WHERE cle = ?) + (SELECT count(*) FROM modeles_attribues WHERE portee = ?)
		+ (SELECT count(*) FROM pannes WHERE machine_id = ?)`, "config_agent:"+portee, portee, id).Scan(&n); err != nil || n != 0 {
		t.Fatalf("restes de la machine supprimée : %d %v", n, err)
	}
	// La suivante (créée de chacune des façons) prend un numéro neuf.
	if _, err := TokenManuel(ctx, b.db, "nouvelle", "admin", t0); err != nil {
		t.Fatal(err)
	}
	nid, _ := IDMachine(ctx, b.db, "nouvelle")
	if nid <= id {
		t.Errorf("numéro %d repris (ancien : %d)", nid, id)
	}
	if err := Supprimer(ctx, b.db, "nouvelle", "admin", t0); err != nil {
		t.Fatal(err)
	}
	if _, err := b.db.Exec(`INSERT INTO machines(nom, statut, type, cree_le) VALUES ('col', 'approuvee', 'collecteur', 1)`); err == nil {
		t.Error("création sans numéro neuf acceptée par la base")
	}
	if _, err := b.db.Exec(`INSERT INTO machines(id, nom, statut, type, cree_le) VALUES (` + idNeuf + `, 'col', 'approuvee', 'collecteur', 1)`); err != nil {
		t.Fatal(err)
	}
	col, _ := IDMachine(ctx, b.db, "col")
	if err := CreerEquipement(ctx, b.db, "switch-bureau", col, "admin", t0); err != nil {
		t.Fatal(err)
	}
	if eq, _ := IDMachine(ctx, b.db, "switch-bureau"); eq <= col || col <= nid {
		t.Errorf("numéros non croissants : %d, %d, %d", nid, col, eq)
	}
}
