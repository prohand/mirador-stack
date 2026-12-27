// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"fmt"
	"testing"
)

// Règles gardées décodées (SPEC § 451) : changer la copie rendue ne change
// pas la suivante, une définition abîmée reste refusée, la réserve est bornée.
func TestDefinitionGardee(t *testing.T) {
	const def = `{"nom":"X","groupe":"g","expr":"up == 0","etiquettes":{"a":"1"}}`
	r, err := definitionGardee(def)
	if err != nil {
		t.Fatal(err)
	}
	r.Etiquettes["a"], r.Expr = "2", "autre"
	if r, err = definitionGardee(def); err != nil || r.Etiquettes["a"] != "1" || r.Expr != "up == 0" {
		t.Errorf("copie partagée : %+v %v", r, err)
	}
	for range 2 {
		if _, err := definitionGardee(`{"inconnu":1}`); err == nil {
			t.Error("définition abîmée acceptée")
		}
	}
	for i := range definitionsMax + 10 {
		if _, err := definitionGardee(fmt.Sprintf(`{"nom":"R%d"}`, i)); err != nil {
			t.Fatal(err)
		}
	}
	definitions.Lock()
	n := len(definitions.par)
	definitions.Unlock()
	if n > definitionsMax {
		t.Errorf("%d définitions gardées", n)
	}
}
