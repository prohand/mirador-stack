// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"strings"
	"testing"
)

// Revue du 16/12 (SPEC § 230.2) : la suppression retire aussi les
// maintenances et dépendances de la machine, détache ses sondes et oublie
// ce qui est rangé sous un ancien nom.
func TestSupprimerReferences(t *testing.T) {
	b := nouveauBanc(t)
	for _, nom := range []string{"routeur", "web1"} {
		if _, err := TokenManuel(ctx, b.db, nom, "admin", t0); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.db.Exec(`UPDATE machines SET statut = 'approuvee'`); err != nil {
		t.Fatal(err)
	}
	if err := Renommer(ctx, b.db, "routeur", "box", "admin", t0); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO maintenances(cible, auteur, cree_le) VALUES ('machine:box', 'admin', 1), ('machine:web1', 'admin', 1)`,
		`INSERT INTO dependances(enfant, parent, cree_le) VALUES ('machine:web1', 'box', 1), ('machine:box', 'web1', 1), ('groupe:dns', 'web1', 1)`,
		`INSERT INTO reglages(cle, valeur, modifie_le) VALUES ('sondes', '[{"nom":"site","type":"http","cible":"https://example.org/","depuis":"serveur","machine":"box"}]', 1)`,
		`INSERT INTO taches(cle, nom, source, machine, cree_le) VALUES ('routeur|systemd|sauv', 'sauv', 'systemd', 'routeur', 1)`,
	} {
		if _, err := b.db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	if err := Supprimer(ctx, b.db, "box", "admin", t0); err != nil {
		t.Fatal(err)
	}
	compte := func(q string) int {
		var n int
		if err := b.db.QueryRow(q).Scan(&n); err != nil {
			t.Fatal(q, err)
		}
		return n
	}
	for q, attendu := range map[string]int{
		`SELECT count(*) FROM maintenances`:                         1, // celle de web1
		`SELECT count(*) FROM dependances`:                          1, // groupe:dns → web1
		`SELECT count(*) FROM taches WHERE machine = 'routeur'`:     0, // ancien nom
		`SELECT count(*) FROM dependances WHERE parent = 'box'`:     0,
		`SELECT count(*) FROM maintenances WHERE cible LIKE '%box'`: 0,
	} {
		if n := compte(q); n != attendu {
			t.Errorf("%s = %d, attendu %d", q, n, attendu)
		}
	}
	var v string
	_ = b.db.QueryRow(`SELECT valeur FROM reglages WHERE cle = 'sondes'`).Scan(&v)
	if strings.Contains(v, `"box"`) || !strings.Contains(v, `"site"`) {
		t.Errorf("sonde : gardée et détachée attendu, %s", v)
	}
}
