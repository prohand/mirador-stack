// SPDX-License-Identifier: GPL-3.0-or-later

package journaux

import (
	"strings"
	"testing"

	"mirador-stack/internal/server/stockage"
)

// Un seul mot, trop court ou trop long pour l'index : il filtre quand même.
func TestRechercheMotHorsIndex(t *testing.T) {
	long := strings.Repeat("a", 70)
	for _, x := range []struct {
		mots, ligne string
		garde       bool
	}{
		{"5", "code 5 reçu", true},
		{"5", "code 50 reçu", false},
		{"a b", "B puis A", true},
		{"a b", "A seul", false},
		{long, "clé " + long, true},
		{long, "clé", false},
		{"code 5", "code 50", true}, // comme avant : le mot court ne compte pas à côté d'un autre
		{"", "tout", true},
		{"...", "tout", true},
	} {
		var bas string
		if g := NouveauFiltreLigne(Requete{Mots: x.mots}).Garde(&stockage.Ligne{T: 1, Msg: x.ligne}, &bas); g != x.garde {
			t.Errorf("%q dans %q : %v", x.mots, x.ligne, g)
		}
	}
}
