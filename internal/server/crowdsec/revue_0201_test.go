// SPDX-License-Identifier: GPL-3.0-or-later

package crowdsec

import (
	"net/netip"
	"testing"
	"time"
)

// Un bannissement fait depuis Mirador n'est pas une attaque : il revient de
// CrowdSec reconnu comme fait à la main.
func TestBanDepuisMiradorALaMain(t *testing.T) {
	s, _ := banc(t)
	t0 := time.Now()
	tour(t, s, t0)
	var vu bool
	s.ApresAlertes = func(l []Alerte) {
		for _, a := range l {
			if a.Valeur == "192.0.2.50" {
				vu = true
				if !ALaMain(a.Scenario) {
					t.Errorf("%q compté comme une attaque", a.Scenario)
				}
			}
		}
	}
	if err := s.Bannir(t.Context(), 0, Mesure{netip.MustParsePrefix("192.0.2.50/32"), "ban", "essai", time.Hour}, t0); err != nil {
		t.Fatal(err)
	}
	tour(t, s, t0.Add(10*time.Second))
	if !vu {
		t.Error("bannissement pas relu")
	}
	if ALaMain("crowdsecurity/ssh-bf") || !ALaMain("manual 'ban' from 'localhost'") {
		t.Error("les autres scénarios ont changé")
	}
}
