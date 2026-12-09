// SPDX-License-Identifier: GPL-3.0-or-later

package heure

import (
	"testing"
	"time"
	_ "time/tzdata" // comme le serveur : base de fuseaux embarquée
)

func TestTrouver(t *testing.T) {
	cas := []struct{ tz, lien, voulu string }{
		{"America/New_York", "", "America/New_York"},
		{":Asia/Tokyo", "", "Asia/Tokyo"},
		{"", "/usr/share/zoneinfo/Europe/Berlin", "Europe/Berlin"},
		{"", "../usr/share/zoneinfo/Australia/Sydney", "Australia/Sydney"},
		{"Pas/Un_Fuseau", "/usr/share/zoneinfo/Europe/Rome", "Europe/Rome"},
		{"/etc/passwd", "", "UTC"},
		{"Local", "", "UTC"},
		{"", "/usr/share/zoneinfo/../../../etc/passwd", "UTC"},
		{"", "", "UTC"},
	}
	for _, c := range cas {
		if got := trouver(c.tz, c.lien); got != c.voulu {
			t.Errorf("trouver(%q, %q) = %q, voulu %q", c.tz, c.lien, got, c.voulu)
		}
	}
}

func TestFuseauDefautValide(t *testing.T) {
	if _, err := time.LoadLocation(FuseauDefaut()); err != nil {
		t.Fatalf("%q : %v", FuseauDefaut(), err)
	}
}

// TestFuseauxIANA : chaque fuseau proposé se charge (base embarquée), sans
// doublon, UTC en tête.
func TestFuseauxIANA(t *testing.T) {
	if len(Fuseaux) < 400 || Fuseaux[0] != "UTC" {
		t.Fatalf("%d fuseaux, premier %q", len(Fuseaux), Fuseaux[0])
	}
	vus := map[string]bool{}
	for _, f := range Fuseaux {
		if vus[f] {
			t.Errorf("doublon : %s", f)
		}
		vus[f] = true
		if _, err := time.LoadLocation(f); err != nil {
			t.Errorf("%s : %v", f, err)
		}
	}
	for _, f := range []string{"Europe/Paris", "America/New_York", "Asia/Tokyo", "Indian/Reunion", "Australia/Sydney"} {
		if !vus[f] {
			t.Errorf("%s absent", f)
		}
	}
}
