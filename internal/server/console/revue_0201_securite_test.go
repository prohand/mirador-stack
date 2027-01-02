// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"testing"
	"time"
)

// Autre réglage enregistré pendant que la liste d'adresses attend sa
// confirmation : il était perdu quand la liste revenait en arrière.
func TestListeAnnuleeGardeLesAutresReglages(t *testing.T) {
	b := nouveauBanc(t)
	ctx, t0 := t.Context(), b.h.maintenant()
	ecrire := func(changer func(*Securite), dt time.Duration) {
		t.Helper()
		s, err := LireSecurite(ctx, b.db)
		if err != nil {
			t.Fatal(err)
		}
		changer(&s)
		if _, err := EcrireSecurite(ctx, b.db, s, "web:admin", "", t0.Add(dt)); err != nil {
			t.Fatal(err)
		}
	}
	ecrire(func(s *Securite) { s.IPs = "192.0.2.1" }, 0)
	ecrire(func(s *Securite) { s.Echecs = 8 }, time.Minute)
	if n, err := AnnulerExpires(ctx, b.db, t0.Add(3*time.Minute)); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if s, _ := LireSecurite(ctx, b.db); s.IPs != "" || s.Echecs != 8 {
		t.Errorf("adresses %q (« » attendu), échecs %d (8 attendu)", s.IPs, s.Echecs)
	}
}
