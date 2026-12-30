// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// Affichage du téléphone au grand écran (SPEC § 467) : ce qui était coupé ou
// caché ne doit pas revenir.
func TestAffichage467(t *testing.T) {
	lire := func(f string) string {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	css, base := lire("statique/mirador.css"), lire("gabarits/base.html")

	// Bas du menu : compte, aides et thème dans un seul bloc, donc rien ne
	// passe dessous ; « .barre-pied » reste en premier (scripts du menu).
	bloc := regexp.MustCompile(`(?s)<div class="barre-bas">\s*<div class="barre-pied">.*?class="bascule-aides".*?class="themes".*?</aside>`)
	if !bloc.MatchString(base) {
		t.Error("menu : compte, aides et thème ne sont plus dans le même bloc")
	}
	for quoi, regle := range map[string]string{
		"menu au clavier : lien choisi caché par le bloc du bas": ".barre { scroll-padding-bottom: 84px; }",
		"menu en haut : entrées hors de l'écran":                 ".appli.menu-haut .barre nav { flex: 1 1 100%; min-width: 0; }",
		"téléphone : nom de machine coupé dans Sondes":           ".groupe-sondes > summary { flex-wrap: wrap; }",
		"tablette : texte long du mode administration":           ".masque-tablette { display: none; }",
		"impression de nuit : pastilles aux couleurs de jour":    ":root:root:root:root .puce.gris { background: #F2F4F7;",
		"champ de filtre : l'iPhone zoome sous 16 px":            ".filtre-series input { min-height: 40px; font-size: 16px; }",
		"bouton ou étiquette coupé au milieu d'un mot":           "a.etiq > * { overflow-wrap: break-word; }",
	} {
		if !strings.Contains(css, regle) {
			t.Errorf("%s : règle absente (%s)", quoi, regle)
		}
	}

	// Un cadre plus étroit que son contenu doit défiler : « hidden » rend des
	// colonnes ou des choix impossibles à atteindre.
	for _, sel := range []string{`\.collecte-cadre`, `:root\[data-apparence="ardoise"\] \.segment`} {
		for _, m := range regexp.MustCompile(`(?m)^\s*`+sel+` \{([^}]*)\}`).FindAllStringSubmatch(css, -1) {
			if strings.Contains(m[1], "overflow: hidden") {
				t.Errorf("%s : contenu coupé sans défilement", sel)
			}
		}
	}

	// Adresses : coupées après « @ », « . » ou « / », jamais au milieu d'un mot.
	if got := string(coupeURL("bob@example.org")); got != "bob@<wbr>example.<wbr>org" {
		t.Errorf("coupeURL : %q", got)
	}
	for f, champ := range map[string]string{"mail": "{{coupeURL .Dest}}", "services": "<small>{{coupeOuFiche .}}</small>", "fiche": "<small>{{coupeOuFiche .}}</small>"} {
		if !strings.Contains(lire("gabarits/pages/"+f+".html"), champ) {
			t.Errorf("%s : adresse coupée n'importe où", f)
		}
	}
}
