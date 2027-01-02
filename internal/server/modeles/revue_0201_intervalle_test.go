// SPDX-License-Identifier: GPL-3.0-or-later

package modeles

import "testing"

// L'agent corrige seul un rythme lent trop court ; à la saisie, il reste
// refusé avec un message.
func TestIntervalleLentTropCourtRefuse(t *testing.T) {
	for doc, accepte := range map[string]bool{
		`{"intervalle_lent":"10s"}`:                     false,
		`{"intervalle":"45s","intervalle_lent":"20s"}`:  false,
		`{"intervalle":"45s"}`:                          true,
		`{"intervalle":"45s","intervalle_lent":"1m0s"}`: true,
	} {
		if err := VerifierDocument([]byte(doc)); (err == nil) != accepte {
			t.Errorf("%s : %v", doc, err)
		}
	}
}
