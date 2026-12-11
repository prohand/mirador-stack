// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import "testing"

// Règles des cartes de gestion (SPEC § 199) : présentes et acceptées par
// le langage restreint.
func TestReglesBmc(t *testing.T) {
	n := 0
	for _, r := range ReglesMirador() {
		if len(r.Nom) < 3 || r.Nom[:3] != "Bmc" {
			continue
		}
		n++
		if _, err := AnalyserExpr(r.Expr); err != nil {
			t.Errorf("%s : %v", r.Nom, err)
		}
	}
	if n != 4 {
		t.Fatalf("%d règles Bmc", n)
	}
}
