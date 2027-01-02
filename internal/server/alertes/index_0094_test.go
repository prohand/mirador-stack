// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"strings"
	"testing"
)

// Historique d'une machine, d'une sonde, d'un conteneur ou d'une application :
// la requête doit écrire l'expression comme l'index de la migration 0094,
// sinon toute la table est relue, étiquettes décodées une à une (SPEC § 625).
func TestHistoriqueFiltreParIndex(t *testing.T) {
	db := baseTest(t)
	for index, f := range map[string]Filtre{
		"alertes_machine":   {Machine: "web1", Limite: 10, Avant: 50, Coupures: map[string]int64{"web1": 5}},
		"alertes_sonde":     {Sonde: "site", Activees: true},
		"alertes_conteneur": {Conteneur: "app"},
		"alertes_service":   {Application: "boutique", Apres: 3},
	} {
		q, args := requeteFiltre(f)
		rows, err := db.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+q, args...)
		if err != nil {
			t.Fatal(err)
		}
		plan := ""
		for rows.Next() {
			var a, b, c int
			var texte string
			if err := rows.Scan(&a, &b, &c, &texte); err != nil {
				t.Fatal(err)
			}
			plan += texte + "\n"
		}
		_ = rows.Close()
		if !strings.Contains(plan, "USING INDEX "+index+" ") || strings.Contains(plan, "TEMP B-TREE") {
			t.Errorf("%s : pas utilisé ou tri de plus :\n%s", index, plan)
		}
	}
}
