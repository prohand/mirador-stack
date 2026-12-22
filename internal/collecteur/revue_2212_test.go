// SPDX-License-Identifier: GPL-3.0-or-later

package collecteur

import (
	"testing"
	"time"
)

// Horloge remise à l'heure : l'horodatage resté dans le futur est oublié
// (revue du 22/12, SPEC § 285).
func TestSansFutur(t *testing.T) {
	m := time.Unix(1_800_000_000, 0)
	for _, c := range []struct {
		ecart time.Duration
		garde bool
	}{{-time.Hour, true}, {time.Second, true}, {time.Hour, false}} {
		h := m.Add(c.ecart).UnixMilli()
		if got := sansFutur(h, m, repetitionTous); (got == h) != c.garde || !c.garde && got != 0 {
			t.Errorf("écart %v : %d", c.ecart, got)
		}
	}
}
