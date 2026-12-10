// SPDX-License-Identifier: GPL-3.0-or-later

package base

import (
	"context"
	"path/filepath"
	"testing"
)

// Migrations 0054 et 0055 (SPEC § 181, revue du 10/12) sur une vraie base
// en version 53 avec des données : les restes des machines supprimées
// partent, ceux des machines présentes restent, et aucun numéro déjà donné
// (machine ou reste) n'est redonné.
func TestMigrationIDsMachines(t *testing.T) {
	db, dir := ouvrirTest(t)
	ctx := context.Background()
	if _, err := migrerJusqua(ctx, db, dir, 53); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO machines(id, nom, cree_le) VALUES (1, 'pve1', 1), (3, 'nas', 1)`,
		`INSERT INTO tokens(machine_id, empreinte, cree_le) VALUES (3, x'01', 1)`,
		// Restes de la machine 7, supprimée avant la correction.
		`INSERT INTO reglages(cle, valeur, modifie_le) VALUES
			('config_agent:machine:1', '{"intervalle":"30s"}', 1),
			('config_agent:machine:7', '{"collecteur":{"unifi":{"mot_de_passe":"chiffre:v1:xx"}}}', 1),
			('config_agent:defaut', '{}', 1),
			('config_agent:groupe:prod', '{}', 1)`,
		`INSERT INTO modeles_attribues(portee, modele, modifie_le) VALUES ('machine:3', 'linux', 1), ('machine:7', 'linux', 1), ('groupe:prod', 'linux', 1)`,
		`INSERT INTO pannes(machine_id, le, type) VALUES (1, 1, 'oom'), (7, 1, 'oom')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s : %v", q, err)
		}
	}
	if _, err := Migrer(ctx, db, filepath.Join(dir, "sauvegardes")); err != nil {
		t.Fatal(err)
	}
	compter := func(q string) int {
		t.Helper()
		var n int
		if err := db.QueryRow(q).Scan(&n); err != nil {
			t.Fatalf("%s : %v", q, err)
		}
		return n
	}
	if n := compter(`SELECT count(*) FROM reglages WHERE cle LIKE 'config_agent:%'`); n != 3 {
		t.Errorf("configurations gardées : %d, attendu 3 (machine:1, defaut, groupe:prod)", n)
	}
	if compter(`SELECT count(*) FROM reglages WHERE cle = 'config_agent:machine:7'`) != 0 ||
		compter(`SELECT count(*) FROM modeles_attribues WHERE portee = 'machine:7'`) != 0 ||
		compter(`SELECT count(*) FROM pannes WHERE machine_id = 7`) != 0 {
		t.Error("restes de la machine 7 (supprimée) encore là")
	}
	if compter(`SELECT count(*) FROM modeles_attribues`) != 2 || compter(`SELECT count(*) FROM pannes`) != 1 ||
		compter(`SELECT count(*) FROM tokens`) != 1 {
		t.Error("données des machines présentes perdues")
	}
	// Le 7 a été donné : la machine suivante prend 8, même par une
	// création qui ne choisit pas son numéro.
	if compter(`SELECT dernier FROM machines_ids`) != 7 {
		t.Errorf("dernier numéro : %d, attendu 7", compter(`SELECT dernier FROM machines_ids`))
	}
	if _, err := db.Exec(`INSERT INTO machines(id, nom, cree_le) VALUES ((SELECT dernier + 1 FROM machines_ids), 'neuve', 1)`); err != nil {
		t.Fatal(err)
	}
	if compter(`SELECT id FROM machines WHERE nom = 'neuve'`) != 8 {
		t.Error("nouvelle machine : numéro 8 attendu")
	}
	// Supprimer la dernière puis recréer sans choisir le numéro : refusé
	// (SQLite reprendrait le 8).
	if _, err := db.Exec(`DELETE FROM machines WHERE id = 8`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO machines(nom, cree_le) VALUES ('reprise', 1)`); err == nil {
		t.Error("numéro 8 redonné après suppression")
	}
	if _, err := db.Exec(`INSERT INTO machines(id, nom, cree_le) VALUES (2, 'trou', 1)`); err == nil {
		t.Error("numéro libre mais déjà passé (2) accepté")
	}
	if _, err := db.Exec(`UPDATE machines SET id = 50 WHERE id = 1`); err == nil {
		t.Error("numéro d'une machine modifié")
	}
	// Les clés étrangères jouent toujours (rien n'a été recréé).
	if _, err := db.Exec(`DELETE FROM machines WHERE id = 3`); err != nil {
		t.Fatal(err)
	}
	if compter(`SELECT count(*) FROM tokens`) != 0 {
		t.Error("ON DELETE CASCADE des jetons perdu")
	}
}
