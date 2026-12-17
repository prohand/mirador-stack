// SPDX-License-Identifier: GPL-3.0-or-later

package debit

import (
	"testing"
	"time"
)

func TestSeau(t *testing.T) {
	t0 := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	b := Nouveau(2, 3) // 2 par seconde, rafale de 3
	for i := range 3 {
		if !b.Prendre(t0) {
			t.Fatalf("rafale : message %d refusé", i)
		}
	}
	if b.Prendre(t0) {
		t.Fatal("seau vide accepté")
	}
	if !b.Prendre(t0.Add(500*time.Millisecond)) || b.Prendre(t0.Add(500*time.Millisecond)) {
		t.Fatal("un jeton par demi-seconde attendu")
	}
	// Longue pause : rempli jusqu'à la rafale, pas au-delà.
	t1 := t0.Add(time.Hour)
	n := 0
	for b.Prendre(t1) {
		n++
	}
	if n != 3 || !b.Dernier().Equal(t1) {
		t.Fatalf("%d jetons après une pause (3 attendus), dernier %v", n, b.Dernier())
	}
}
