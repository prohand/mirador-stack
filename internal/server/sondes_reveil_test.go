// SPDX-License-Identifier: GPL-3.0-or-later

package server

import "testing"

// SPEC § 523 : les alertes ne sont réévaluées que si une sonde tombe (deux
// échecs de suite) ou revient, pas à chaque essai.
func TestSondesBasses(t *testing.T) {
	var b sondesBasses
	for i, c := range []struct {
		machine int64
		sonde   string
		echecs  int
		attendu bool
	}{
		{0, "site", 0, false}, // marche
		{0, "site", 1, false}, // premier échec : à confirmer
		{0, "site", 0, false}, // fausse alerte
		{0, "site", 1, false},
		{0, "site", 2, true}, // tombée
		{0, "site", 3, false},
		{7, "site", 2, true},  // même nom, autre collecteur
		{0, "site", 0, true},  // revenue
		{0, "site", 0, false}, // déjà dit
		{7, "site", 0, true},
		{0, "nas", 5, true}, // serveur redémarré pendant la panne
	} {
		if got := b.noter(c.machine, c.sonde, c.echecs); got != c.attendu {
			t.Errorf("étape %d (%+v) : %v", i, c, got)
		}
	}
}

func TestSondesBassesBornees(t *testing.T) {
	b := sondesBasses{m: map[string]bool{}}
	for i := range int64(maxSondesBasses + 10) {
		b.noter(i, "x", 2)
	}
	if len(b.m) > maxSondesBasses {
		t.Errorf("%d sondes gardées", len(b.m))
	}
}
