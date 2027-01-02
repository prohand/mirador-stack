// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"io/fs"
	"os/exec"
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
	// Style de Leazone (bulle, légende au-dessus, valeurs en tableau, SPEC § 622) : ce thème seulement.
	if n := strings.Count(css, "--courbe-bulle:"); n != 1 {
		t.Errorf("--courbe-bulle posé %d fois, une seule attendue (thème Leazone)", n)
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

// Repères de l'axe : 2 à 5 pas ronds, le dernier au-dessus de la plus haute
// valeur ; points seuls entre deux trous : les seuls dessinés.
func TestGraduationsLeazone(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node absent")
	}
	js, err := fs.ReadFile(fichiers, "statique/graphes.js")
	if err != nil {
		t.Fatal(err)
	}
	morceau := func(debut, fin string) string {
		_, s, ok := strings.Cut(string(js), debut)
		s, _, ok2 := strings.Cut(s, fin)
		if !ok || !ok2 {
			t.Fatalf("morceau introuvable : %q", debut)
		}
		return debut + s
	}
	script := morceau("function enOctets(u)", "function formaterAxe(") + morceau("function graduations(", "// quandBulle") + `
var o = [[100,"percent"],[1,"percentunit"],[36349,"nombre"],[1632,"req/min"],[0.15,""],[3,""],[3*1024*1024*1024,"bytes"],[700*1024,"Bps"]].map(function (c) {
  var p = graduations(c[0], c[1]), n = Math.ceil(c[0] / p - 1e-9);
  if (n < 2 || n > 5) { throw new Error(c + " : " + n + " pas"); }
  return p;
});
o.push(pointsSeuls({ data: [[], [1, null, 3, null, 5, 6, null, 8]] }, 1).join("-"));
console.log(o.join("|"));`
	sortie, err := exec.Command(node, "-e", script).CombinedOutput() // #nosec G204 -- test
	if err != nil {
		t.Fatalf("%v\n%s", err, sortie)
	}
	if g, veut := strings.TrimSpace(string(sortie)), "25|0.25|10000|500|0.05|1|1073741824|262144|0-2-7"; g != veut {
		t.Errorf("repères : %s\nattendu : %s", g, veut)
	}
}

// Titres de colonnes : le réglage d'un thème ne doit pas passer devant ceux,
// sans hauteur, des groupes d'alertes. Ils s'écrivaient par-dessus la première
// alerte avec « Leazone » (SPEC § 623).
func TestTitresCachesDesGroupesAlertes(t *testing.T) {
	b, err := fs.ReadFile(fichiers, "statique/mirador.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(b)
	if !strings.Contains(css, ".bloc-alertes .groupe-alertes thead th { height: 0;") {
		t.Fatal("règle des titres sans hauteur introuvable")
	}
	trop := regexp.MustCompile(`:root\[data-apparence="[a-z]+"\] thead th \{[^}]*(?:font-size|line-height|height|padding)`)
	if m := trop.FindString(css); m != "" {
		t.Errorf("%s : à écrire :where(:root[…]) thead th", m)
	}
}
