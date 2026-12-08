// SPDX-License-Identifier: GPL-3.0-or-later

package heure

import (
	"testing"
	"time"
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
