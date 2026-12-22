// SPDX-License-Identifier: GPL-3.0-or-later

package durees

import (
	"math"
	"testing"
	"time"
)

func TestTexteEtPrecise(t *testing.T) {
	const j = 24 * time.Hour
	for _, x := range []struct {
		d              time.Duration
		texte, precise string
	}{
		{0, "0 s", "0 s"},
		{40 * time.Second, "40 s", "40 s"},
		{time.Minute, "1 min", "1 min"},
		{3*time.Minute + 5*time.Second, "3 min", "3 min 05 s"},
		{59*time.Minute + 59*time.Second, "59 min", "59 min 59 s"},
		{2 * time.Hour, "2 h", "2 h"},
		{2*time.Hour + 5*time.Minute + 9*time.Second, "2 h 05", "2 h 05"},
		{47*time.Hour + 10*time.Minute, "47 h 10", "47 h 10"},
		{2 * j, "2 j", "2 j"},
		{4*j + 2*time.Hour, "4 j", "4 j 2 h"},
		{400 * j, "400 j", "400 j"},
		{-90 * time.Minute, "-1 h 30", "-1 h 30"},
		{math.MinInt64, "-106751 j", "-106751 j 23 h"},
	} {
		if g := Texte(x.d); g != x.texte {
			t.Errorf("Texte(%v) = %q, attendu %q", x.d, g, x.texte)
		}
		if g := Precise(x.d); g != x.precise {
			t.Errorf("Precise(%v) = %q, attendu %q", x.d, g, x.precise)
		}
	}
}

func TestMesure(t *testing.T) {
	for s, attendu := range map[float64]string{
		0: "0 s", 0.0004: "0,4 ms", 0.003: "3 ms", 0.00996: "10 ms", 0.045: "45 ms", 0.9996: "1 s", 1.23: "1,2 s", 5: "5 s",
		9.96: "10 s", 59.7: "1 min", 185: "3 min 05 s", 7500: "2 h 05", 352800: "4 j 2 h", 1e12: "11574074 j", -0.2: "-200 ms",
		math.Inf(1): "+Inf",
	} {
		if g := Mesure(s); g != attendu {
			t.Errorf("Mesure(%v) = %q, attendu %q", s, g, attendu)
		}
	}
	if g := Mesure(math.NaN()); g != "NaN" {
		t.Errorf("Mesure(NaN) = %q", g)
	}
}
