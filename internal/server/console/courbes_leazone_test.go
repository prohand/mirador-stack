// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// TestCourbesLeazone : le thème « Leazone » a ses huit couleurs de courbes, de
// jour et de nuit (les deux blocs de nuit sont comparés par
// TestContrastesApparences), et un dégradé sous une courbe seule (SPEC § 613).
// Les autres thèmes gardent les couleurs et la teinte unie d'avant.
func TestCourbesLeazone(t *testing.T) {
	brut, err := fs.ReadFile(fichiers, "statique/mirador.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(brut)
	re := regexp.MustCompile(`--serie-([1-8]): (#[0-9A-F]{6});`)
	for _, sel := range []string{
		`:root[data-apparence="leazone"] {`,
		`:root[data-apparence="leazone"]:not([data-theme="clair"]) {`,
		`:root[data-apparence="leazone"][data-theme="sombre"] {`,
	} {
		_, bloc, ok := strings.Cut(css, sel)
		if !ok {
			t.Fatalf("bloc %q absent", sel)
		}
		bloc, _, _ = strings.Cut(bloc, "}")
		vues := map[string]bool{}
		for _, m := range re.FindAllStringSubmatch(bloc, -1) {
			vues[m[2]] = true
		}
		if len(vues) != 8 {
			t.Errorf("%s : %d couleurs de courbes différentes, 8 attendues", sel, len(vues))
		}
	}
	// Le dégradé n'est demandé que par ce thème, et le script sait le dessiner.
	if n := strings.Count(css, "--courbe-degrade:"); n != 1 {
		t.Errorf("--courbe-degrade posé %d fois, une seule attendue (thème Leazone)", n)
	}
	js, err := fs.ReadFile(fichiers, "statique/graphes.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{`getPropertyValue("--courbe-degrade")`, `createLinearGradient`, `seule ? fondCourbe(c)`} {
		if !strings.Contains(string(js), r) {
			t.Errorf("graphes.js : %q absent", r)
		}
	}
}
