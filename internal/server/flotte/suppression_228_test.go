// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import "testing"

// SPEC § 228.1 : ce qui est rangé sous le NOM de la machine part avec elle
// (tâches, SSH, changements) ; ce qui appartient à une autre machine, ou à
// toutes, reste. Une tâche « ping » est gardée, détachée de la machine.
func TestSupprimerParNom(t *testing.T) {
	b := nouveauBanc(t)
	for _, nom := range []string{"web1", "web10"} {
		if _, err := TokenManuel(ctx, b.db, nom, "admin", t0); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{
		`INSERT INTO taches(cle, nom, source, machine, cree_le) VALUES ('web1|systemd|sauv', 'sauv', 'systemd', 'web1', 1)`,
		`INSERT INTO taches(cle, nom, source, machine, cree_le) VALUES ('ping|1', 'cron', 'ping', 'web1', 1)`,
		`INSERT INTO taches(cle, nom, source, machine, cree_le) VALUES ('web10|systemd|sauv', 'sauv', 'systemd', 'web10', 1)`,
		`INSERT INTO taches_executions(cle, fin) VALUES ('web1|systemd|sauv', 5), ('web10|systemd|sauv', 5)`,
		`INSERT INTO ssh_adresses(machine, adresse, premiere, derniere) VALUES ('web1', '192.0.2.1', 1, 1), ('web10', '192.0.2.1', 1, 1)`,
		`INSERT INTO ssh_connues(prefixe, machine, par, le) VALUES ('192.0.2.1/32', 'web1', 'admin', 1), ('192.0.2.2/32', '', 'admin', 1)`,
		`INSERT INTO changements(machine, le, type, detail) VALUES ('web1', 1, 'noyau', 'x'), ('web10', 1, 'noyau', 'x')`,
		`INSERT INTO changements_etat(cle, valeur) VALUES ('noyau|web1', '6.1'), ('pkg|web1|curl|8', '1'), ('noyau|web10', '6.1'), ('ct|web10|web1', 'x')`,
	} {
		if _, err := b.db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	if err := Supprimer(ctx, b.db, "web1", "admin", t0); err != nil {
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
		`SELECT count(*) FROM taches WHERE machine = 'web1'`:                                   0,
		`SELECT count(*) FROM taches WHERE cle = 'ping|1' AND machine = ''`:                    1,
		`SELECT count(*) FROM taches WHERE machine = 'web10'`:                                  1,
		`SELECT count(*) FROM taches_executions`:                                               1,
		`SELECT count(*) FROM ssh_adresses`:                                                    1,
		`SELECT count(*) FROM ssh_connues`:                                                     1,
		`SELECT count(*) FROM changements`:                                                     1,
		`SELECT count(*) FROM changements_etat`:                                                2,
		`SELECT count(*) FROM changements_etat WHERE cle LIKE '%|web1' OR cle LIKE '%|web1|%'`: 0 + 1, // « ct|web10|web1 » : conteneur de web10
	} {
		if n := compte(q); n != attendu {
			t.Errorf("%s = %d, attendu %d", q, n, attendu)
		}
	}
}
