// SPDX-License-Identifier: GPL-3.0-or-later

package traficweb

import (
	"context"
	"strings"
	"testing"
)

// « Masquer aussi l'historique » : alertes finies et messages (SPEC § 313).
func TestMasquerAlertes(t *testing.T) {
	db := baseTest(t)
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO alertes(id, regle, etiquettes, gravite, etat, debut, resume) VALUES (1, 'TraficWebScan', '{"adresse":"203.0.113.7","instance":"web"}', 'info', 'resolue', 1, 'Balayage depuis 203.0.113.7')`,
		`INSERT INTO alertes(id, regle, etiquettes, gravite, etat, debut, resume) VALUES (2, 'TraficWebScan', '{"adresse":"203.0.113.7"}', 'info', 'active', 1, 'x')`,
		`INSERT INTO alertes(id, regle, etiquettes, gravite, etat, debut, resume) VALUES (3, 'Autre', '{"adresse":"203.0.113.7"}', 'info', 'resolue', 1, 'x')`,
		`INSERT INTO envois(le, canal, groupe, gravite, type, statut, texte) VALUES (1, 'telegram', 'g', 'info', 'alerte', 'ok', 'Balayage depuis 203.0.113.7')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := MasquerClients(ctx, db, AdressesMasquees); err != nil {
		t.Fatal(err)
	}
	lire := func(q string) (s string) {
		if err := db.QueryRow(q).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if s := lire(`SELECT etiquettes || resume FROM alertes WHERE id = 1`) + lire(`SELECT texte FROM envois`); strings.Contains(s, "203.0.113.7") || !strings.Contains(s, `"instance":"web"`) {
		t.Errorf("adresse gardée : %s", s)
	}
	if s := lire(`SELECT group_concat(etiquettes) FROM alertes WHERE id > 1`); strings.Count(s, "203.0.113.7") != 2 {
		t.Errorf("alerte en cours ou autre règle changée : %s", s)
	}
}
