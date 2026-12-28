// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"reflect"
	"testing"

	essais "mirador-stack/internal/sondes"
)

// Aperçu (SPEC § 278) : compte ce qui cite la machine, et reste d'accord
// avec ce que font vraiment le renommage et la suppression.
func TestApercuMachine(t *testing.T) {
	b := nouveauBanc(t)
	poserReferences(t, b)
	for _, q := range []string{
		`INSERT INTO maintenances(cible, auteur, cree_le) VALUES ('machine:pve1', 'admin', 1), ('machine:pve10', 'admin', 1)`,
		`INSERT INTO dependances(enfant, parent, cree_le) VALUES ('machine:pve1', 'ping', 1), ('machine:pve10', 'pve1', 1), ('machine:pve10', 'ping', 1)`,
		`INSERT INTO changements(le, machine, type, detail) VALUES (1, 'pve1', 'noyau', 'x')`,
		// Revue du 25/12 : points acceptés, pare-feu, IPAM, conteneurs, relevés, vagues.
		`INSERT INTO reglages(cle, valeur, modifie_le) VALUES ('cyber.acceptes', '[{"cle":"port|pve1|22","texte":"x","par":"a","le":1},{"cle":"tls|pve1","texte":"sonde","par":"a","le":1}]', 1),
			('parefeu', '{"pve1":{}}', 1), ('ipam', '{"voisins_exclus":["pve1"]}', 1), ('dependances_conteneurs', 'pve1/app -> db', 1),
			('config_agent:machine:99', '{"collecteur":{"sondes":[{"machine":"pve1"},{"machine":"pve10"}],"unifi":{"machine":"pve1"}}}', 1),
			('maj.vagues', '{"version":"0.7.0","vagues":[{"genre":"machine","valeur":"pve1"},{"genre":"site","valeur":"pve1"}],"pause":true}', 1)`,
		`INSERT INTO interventions(machine_id, le, texte, qui, ecrit_le) SELECT id, 1, 'disque changé', 'a', 1 FROM machines WHERE nom IN ('pve1', 'pve10')`,
		`INSERT INTO equipements_collecteur(machine_id, collecteur_id, rattache_le) SELECT a.id, b.id, 1 FROM machines a, machines b WHERE a.nom = 'pve10' AND b.nom = 'pve1'`,
	} {
		if _, err := b.db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	if _, err := b.db.Exec(`UPDATE machines SET type = 'collecteur', statut = 'approuvee' WHERE nom = 'pve1'`); err != nil {
		t.Fatal(err)
	}
	if err := EnregistrerSondes(ctx, b.db, []essais.Sonde{{Nom: "box", Type: essais.TCP, Cible: "192.168.1.1:443", Depuis: "pve1", Machine: "pve1"},
		{Nom: "web", Type: essais.TCP, Cible: "192.168.1.2:443", Depuis: "serveur", Machine: "pve1"}}, "admin", t0); err != nil {
		t.Fatal(err)
	}
	apercu := func(nom string) ApercuMachine {
		t.Helper()
		a, err := Apercu(ctx, b.db, nom)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	attendu := ApercuMachine{Taches: 1, Pings: 1, Sondes: 2, SondesDepuis: 1, Equipements: 1, Maintenances: 1, Dependances: 2, SSHConnues: 1,
		Webhooks: 1, Exclusions: 2, Invites: 1, Applications: []string{"Site"}, Reglages: 8, Changements: 1, Carnet: 1,
		Releves: 2, Acceptes: 1, Vagues: 1}
	if a := apercu("pve1"); !reflect.DeepEqual(a, attendu) {
		t.Errorf("aperçu\nreçu    %+v\nattendu %+v", a, attendu)
	}
	// Noms refusés : les mêmes que Renommer.
	for _, n := range []string{"pve1", "pve10", "pas bon", "ajouter", ""} {
		if VerifierNouveauNom(ctx, b.db, "pve1", n) == nil {
			t.Errorf("nom %q accepté", n)
		}
		if n != "pve1" && Renommer(ctx, b.db, "pve1", n, "admin", t0) == nil {
			t.Errorf("Renommer accepte %q", n)
		}
	}
	if err := VerifierNouveauNom(ctx, b.db, "pve1", "hv1"); err != nil {
		t.Fatal(err)
	}
	if err := Renommer(ctx, b.db, "pve1", "hv1", "admin", t0); err != nil {
		t.Fatal(err)
	}
	// Tout a suivi : plus rien à l'ancien nom, tout au nouveau.
	if a := apercu("pve1"); !reflect.DeepEqual(a, ApercuMachine{}) {
		t.Errorf("reste à l'ancien nom : %+v", a)
	}
	attendu.AnciensNoms = []string{"pve1"}
	if a := apercu("hv1"); !reflect.DeepEqual(a, attendu) {
		t.Errorf("après renommage\nreçu    %+v\nattendu %+v", a, attendu)
	}
	// Suppression : rien ne reste, sauf l'application et la
	// vague (gardées telles quelles ; vide, elle met le déploiement en pause).
	if err := EnregistrerSondes(ctx, b.db, []essais.Sonde{{Nom: "web", Type: essais.TCP, Cible: "192.168.1.2:443", Depuis: "serveur", Machine: "hv1"}}, "admin", t0); err != nil {
		t.Fatal(err)
	}
	if err := Supprimer(ctx, b.db, "hv1", "admin", t0); err != nil {
		t.Fatal(err)
	}
	if a := apercu("hv1"); !reflect.DeepEqual(a, ApercuMachine{Applications: []string{"Site"}, Vagues: 1}) {
		t.Errorf("reste après suppression : %+v", a)
	}
}
