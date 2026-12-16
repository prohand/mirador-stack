// SPDX-License-Identifier: GPL-3.0-or-later

package modeles

import (
	"testing"

	"mirador-stack/internal/server/alertes"
)

// Marges de retour des modèles livrés (SPEC § 224.11) : chaque règle à
// marge est valide (expression de retour calculable) et la marge arrive
// dans la règle enregistrée.
func TestMargesRetourFournies(t *testing.T) {
	n := 0
	for _, m := range Fournis() {
		for _, rm := range m.Regles {
			if rm.MargeRetour == 0 {
				continue
			}
			n++
			r := m.RegleAlerte(rm)
			if r.MargeRetour != rm.MargeRetour {
				t.Errorf("%s : marge perdue", rm.Nom)
			}
			if _, err := r.Valider(); err != nil {
				t.Errorf("%s : %v", rm.Nom, err)
			}
			if _, err := alertes.ExprRetour(r.Expr, r.MargeRetour); err != nil {
				t.Errorf("%s : %v", rm.Nom, err)
			}
		}
	}
	if n < 10 {
		t.Errorf("%d règles à marge seulement", n)
	}
}
