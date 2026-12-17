// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"testing"
	"time"
)

// Revue du 16/12 (SPEC § 230.3) : condensé du jour, la limite ne compte
// que les infos ; des avertissements plus récents ne les font pas sortir.
func TestInfosPeriode(t *testing.T) {
	db := baseTest(t)
	if _, err := db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, fin) VALUES ('MiseAJour', '{}', 'info', 'active', 100, 100, 0)`); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 5; i++ {
		if _, err := db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, fin) VALUES ('Oscille', '{}', 'warning', 'resolue', ?, ?, ?)`, i*1000, i*1000, i*1000+500); err != nil {
			t.Fatal(err)
		}
	}
	as, err := InfosPeriode(context.Background(), db, time.UnixMilli(0), time.UnixMilli(20000), 3)
	if err != nil || len(as) != 1 || as[0].Regle != "MiseAJour" {
		t.Fatalf("%v : %+v", err, as)
	}
}
