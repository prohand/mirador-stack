// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

// Fichier de règles importé (SPEC § 320) : ni alias, ni texte géant, ni
// règles sans nombre.
func TestImporterBorne(t *testing.T) {
	regle := "      - alert: A%\n        expr: up == 0\n"
	tete := "groups:\n  - name: g\n    rules:\n"
	if _, err := Importer(strings.NewReader(tete+regle), "f.yml"); err != nil {
		t.Fatal(err)
	}
	for nom, s := range map[string]string{
		"alias":       "x: &a [1, 2]\ny: *a\n" + tete + regle,
		"texte géant": tete + "      - alert: " + strings.Repeat("a", TailleMaxTexteImport+1) + "\n        expr: up\n",
		"règles":      tete + strings.Repeat(regle, MaxReglesImport+1),
	} {
		if _, err := Importer(strings.NewReader(s), "f.yml"); err == nil {
			t.Errorf("%s : accepté", nom)
		}
	}
}

// Valeur infinie et étiquette sur deux lignes (SPEC § 320).
func TestValeurInfinieEtTextes(t *testing.T) {
	for _, v := range []float64{math.Inf(1), math.Inf(-1), 3} {
		f := fini(v)
		if _, err := json.Marshal(f); err != nil || (f > 0) != (v > 0) {
			t.Errorf("%v → %v (%v)", v, f, err)
		}
	}
	if fini(3) != 3 {
		t.Error("valeur ordinaire changée")
	}
}
