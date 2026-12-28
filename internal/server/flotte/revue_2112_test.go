// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"strings"
	"testing"
)

// poserReferences : pve1 citée partout où une machine l'est par son nom.
func poserReferences(t *testing.T, b *banc) {
	t.Helper()
	for _, n := range []string{"pve1", "ping", "pve10"} {
		if _, err := TokenManuel(ctx, b.db, n, "admin", t0); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{
		`INSERT INTO taches(cle, nom, source, machine, cree_le) VALUES
			('pve1|pve|nuit', 'nuit', 'pve', 'pve1', 1), ('pve10|pve|nuit', 'nuit', 'pve', 'pve10', 1),
			('ping|7', 'script', 'ping', 'pve1', 1), ('ping|systemd|x', 'x', 'systemd', 'ping', 1)`,
		`INSERT INTO taches_executions(cle, fin) VALUES ('pve1|pve|nuit', 10), ('pve1|pve|autre', 10), ('pve10|pve|nuit', 10), ('ping|7', 10), ('ping|systemd|x', 10)`,
		`INSERT INTO ssh_adresses(machine, adresse, premiere, derniere) VALUES ('pve1', '203.0.113.7', 1, 1)`,
		`INSERT INTO ssh_connues(prefixe, machine, par, le) VALUES ('203.0.113.7/32', 'pve1', 'admin', 1)`,
		`INSERT INTO webhooks_entrants(id, nom, format, jeton, cree_le) VALUES (1, 'kuma', 'uptime-kuma', 'x', 1)`,
		`INSERT INTO webhooks_entrants_machines(webhook_id, source, machine) VALUES (1, 'Site', 'pve1')`,
		`INSERT INTO reglages(cle, valeur, modifie_le) VALUES
			('alertes.sauf', '{"DisquePlein":["pve1","pve10"],"RamHaute":["pve1"]}', 1),
			('taches.invites_exclus', '[{"machine":"pve1","id":"100","qui":"a","le":1},{"machine":"pve10","id":"100","qui":"a","le":1}]', 1),
			('services_metier', '[{"nom":"Site","composants":[{"sorte":"machine","nom":"pve1","cle":true},{"sorte":"conteneur","nom":"pve1/web"},{"sorte":"sonde","nom":"pve1"}]}]', 1),
			('etiquettes_elements', '{"m:pve1":{"a":"b"},"c:pve1/web":{"a":"b"},"s:pve1":{"a":"b"},"m:pve10":{"a":"b"}}', 1),
			('objectifs_disponibilite', '{"m:pve1":99.9}', 1),
			('sauvegardes_couverture', '{"actif":true,"exclus":{"pve1":"labo"},"ignorees":{"pve1|pve|test":{"nom":"x"}},"manuelles":{"pve10":{"jours":30}}}', 1),
			('ipam.dhcp_connus', '[{"collecteur":"pve1","serveur":"192.168.1.1","qui":"a","le":1},{"collecteur":"pve10","serveur":"192.168.1.1","qui":"a","le":1},{"collecteur":"hv1","serveur":"10.0.0.1","qui":"a","le":1}]', 1)`,
	} {
		if _, err := b.db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
}

// Revue du 21/12 (SPEC § 274) : ce qui est rangé sous le nom d'une machine
// la suit au renommage, et part avec elle à la suppression.
func TestReferencesParNom(t *testing.T) {
	b := nouveauBanc(t)
	poserReferences(t, b)
	reglage := func(cle string) string {
		var v string
		if err := b.db.QueryRow(`SELECT valeur FROM reglages WHERE cle = ?`, cle).Scan(&v); err != nil {
			t.Fatal(cle, err)
		}
		return v
	}
	tout := func() string {
		var l []string
		for _, q := range []string{
			`SELECT coalesce(group_concat(cle || '=' || machine, ' '), '') FROM (SELECT * FROM taches ORDER BY cle)`,
			`SELECT coalesce(group_concat(cle, ' '), '') FROM (SELECT * FROM taches_executions ORDER BY cle)`,
			`SELECT coalesce(group_concat(machine, ' '), '') FROM ssh_adresses`,
			`SELECT coalesce(group_concat(machine, ' '), '') FROM ssh_connues`,
			`SELECT coalesce(group_concat(machine, ' '), '') FROM webhooks_entrants_machines`,
		} {
			var v string
			if err := b.db.QueryRow(q).Scan(&v); err != nil {
				t.Fatal(q, err)
			}
			l = append(l, v)
		}
		for _, c := range []string{"alertes.sauf", "taches.invites_exclus", "services_metier", "etiquettes_elements", "objectifs_disponibilite", "sauvegardes_couverture", "ipam.dhcp_connus"} {
			l = append(l, reglage(c))
		}
		return strings.Join(l, "\n")
	}
	verifier := func(quand string, attendu ...string) {
		t.Helper()
		if v := tout(); v != strings.Join(attendu, "\n") {
			t.Errorf("%s :\n%s\n--- attendu :\n%s", quand, v, strings.Join(attendu, "\n"))
		}
	}
	var avant, apres int
	generation := func() (n int) {
		_ = b.db.QueryRow(`SELECT coalesce(max(valeur), 0) FROM generations WHERE nom = 'regles'`).Scan(&n)
		return
	}
	avant = generation()
	if err := Renommer(ctx, b.db, "pve1", "hv1", "admin", t0); err != nil {
		t.Fatal(err)
	}
	if apres = generation(); apres == avant {
		t.Error("le moteur d'alertes doit relire les exclusions")
	}
	verifier("renommage",
		`hv1|pve|nuit=hv1 ping|7=hv1 ping|systemd|x=ping pve10|pve|nuit=pve10`,
		`hv1|pve|autre hv1|pve|nuit ping|7 ping|systemd|x pve10|pve|nuit`,
		`hv1`, `hv1`, `hv1`,
		`{"DisquePlein":["hv1","pve10"],"RamHaute":["hv1"]}`,
		`[{"machine":"hv1","id":"100","qui":"a","le":1},{"machine":"pve10","id":"100","qui":"a","le":1}]`,
		`[{"composants":[{"cle":true,"nom":"hv1","sorte":"machine"},{"nom":"hv1/web","sorte":"conteneur"},{"nom":"pve1","sorte":"sonde"}],"nom":"Site"}]`,
		`{"c:hv1/web":{"a":"b"},"m:hv1":{"a":"b"},"m:pve10":{"a":"b"},"s:pve1":{"a":"b"}}`,
		`{"m:hv1":99.9}`,
		`{"actif":true,"exclus":{"hv1":"labo"},"ignorees":{"hv1|pve|test":{"nom":"x"}},"manuelles":{"pve10":{"jours":30}}}`,
		`[{"collecteur":"hv1","serveur":"192.168.1.1","qui":"a","le":1},{"collecteur":"pve10","serveur":"192.168.1.1","qui":"a","le":1}]`)

	// Une machine « ping » ne touche pas aux tâches « ping|<numéro> ».
	if err := Renommer(ctx, b.db, "ping", "pong", "admin", t0); err != nil {
		t.Fatal(err)
	}
	if err := Supprimer(ctx, b.db, "hv1", "admin", t0); err != nil {
		t.Fatal(err)
	}
	verifier("suppression",
		`ping|7= pong|systemd|x=pong pve10|pve|nuit=pve10`,
		`ping|7 pong|systemd|x pve10|pve|nuit`,
		``, ``, ``,
		`{"DisquePlein":["pve10"]}`,
		`[{"machine":"pve10","id":"100","qui":"a","le":1}]`,
		`[{"composants":[{"cle":true,"nom":"hv1","sorte":"machine"},{"nom":"hv1/web","sorte":"conteneur"},{"nom":"pve1","sorte":"sonde"}],"nom":"Site"}]`,
		`{"m:pve10":{"a":"b"},"s:pve1":{"a":"b"}}`,
		`{}`,
		`{"actif":true,"exclus":{},"ignorees":{},"manuelles":{"pve10":{"jours":30}}}`,
		`[{"collecteur":"pve10","serveur":"192.168.1.1","qui":"a","le":1}]`)
}
