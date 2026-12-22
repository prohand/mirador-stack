// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"io/fs"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestRucheToutesLargeurs : pour N cases par rangée pleine, la suivante en a
// N - 1, décalées : la première case décalée est la N+1, puis toutes les
// 2N - 1. Les largeurs se suivent sans trou (SPEC § 294).
func TestRucheToutesLargeurs(t *testing.T) {
	brut, err := fs.ReadFile(fichiers, "statique/mirador.css")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`@container (?:\(min-width: (\d+)px\))?(?: and )?(?:\(max-width: (\d+)\.9px\))? \{ \.ruche-cases \{ max-width: (\d+)px; \} \.ruche \.h:nth-child\((\d+)n \+ (\d+)\) \{ margin-left: (\d+)px; \} \}`)
	regles := re.FindAllStringSubmatch(string(brut), -1)
	if len(regles) != 16 {
		t.Fatalf("%d règles de ruche, 16 attendues", len(regles))
	}
	suivant := 0
	for i, r := range regles {
		var v [7]int
		for k := 1; k < 7; k++ {
			if r[k] != "" {
				if v[k], err = strconv.Atoi(r[k]); err != nil {
					t.Fatal(err)
				}
			}
		}
		pas := 90
		if v[6] == 37 {
			pas = 74
		}
		n := v[3] / pas
		if v[1] != suivant || v[4] != 2*n-1 || v[5] != n+1 || (v[1] > 0 && v[1] < v[3]-4) {
			t.Errorf("règle fausse (N = %d) : %s", n, r[0])
		}
		if i == len(regles)-1 && r[2] != "" {
			t.Error("la dernière règle doit aller jusqu'aux plus grands écrans")
		}
		suivant = v[2] + 1
	}
}

// TestTabletteEtContraste : tableaux entiers sur tablette, couleurs utiles
// gardées dans le contraste élevé de Windows (SPEC § 294).
func TestTabletteEtContraste(t *testing.T) {
	brut, err := fs.ReadFile(fichiers, "statique/mirador.css")
	if err != nil {
		t.Fatal(err)
	}
	_, bloc, ok := strings.Cut(string(brut), "/* --- Tablette, téléphone couché, contraste élevé (SPEC § 294)")
	if !ok {
		t.Fatal("bloc de la SPEC § 294 introuvable")
	}
	for _, r := range []string{
		"@media screen and (min-width: 641px) and (max-width: 1199px) {", // jamais à l'impression
		"@media (max-height: 500px) and (min-width: 641px) {",
		"@media (forced-colors: active) {",
		".barres-jours, .barre-etat, .point,",
		"background: Highlight; color: HighlightText;",
	} {
		if !strings.Contains(bloc, r) {
			t.Errorf("règle absente : %s", r)
		}
	}
	if !strings.Contains(string(brut), ".segment a { column-gap: 5px; }") {
		t.Error("tablette : espace avant le compteur d'un onglet perdu")
	}
}
