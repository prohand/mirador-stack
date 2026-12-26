// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"testing"

	"mirador-stack/internal/server/alertes"
)

// SPEC § 391 : la pastille du téléphone ne compte plus les alertes mises de
// côté par une autre panne, comme le menu. Silence et maintenance comptent.
func TestPastilleSansAlertesMasquees(t *testing.T) {
	db := baseTest(t)
	raisons := map[string]string{"pve1": "", "vm1": "dépendance : pve1 en panne", "vm2": "inhibée par AgentMuet (vm2)",
		"nas": "silence 3", "sw1": "maintenance 1 (*)", "prise": ""}
	for m := range raisons {
		etat, prise := "active", 0
		if m == "prise" {
			prise = 5
		}
		if _, err := db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, acquittee_le) VALUES ('X', ?, 'critical', ?, 1, ?)`,
			`{"alertname":"X","instance":"`+m+`"}`, etat, prise); err != nil {
			t.Fatal(err)
		}
	}
	raison := func(a *alertes.Alerte) string { return raisons[a.Machine()] }
	if n := alertesEnCours(context.Background(), db, raison); n != 3 {
		t.Errorf("pastille : %d, attendu 3 (pve1, nas, sw1)", n)
	}
	if n := alertesEnCours(context.Background(), db, nil); n != 5 {
		t.Errorf("sans aiguilleur : %d, attendu 5", n)
	}
}
