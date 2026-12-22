// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Cartes serrées sur téléphone (SPEC § 287) : le format vaut pour tous les
// tableaux en cartes, sauf ceux qui ont leur propre mise en page.
func TestCartesSerrees(t *testing.T) {
	js, err := os.ReadFile("statique/js/14-phone.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, voulu := range []string{
		`t.setAttribute("data-cartes", "serrees")`,
		`var PROPRE = ".table-alertes, .tab-so, .tab-ct, .table-audit, .parc, .table-attente, .table-comptes"`,
		`c.hasAttribute("data-rien") || vide(c)`,
	} {
		if !strings.Contains(string(js), voulu) {
			t.Errorf("14-phone.js : %q absent", voulu)
		}
	}
	css, err := os.ReadFile("statique/mirador.css")
	if err != nil {
		t.Fatal(err)
	}
	// Chaque place posée par le script a sa règle.
	for _, place := range []string{"choix", "titre", "etat", "menu", "vide"} {
		if !strings.Contains(string(js), `place = "`+place+`"`) || !strings.Contains(string(css), `td[data-place="`+place+`"]`) {
			t.Errorf("place %q : script ou style manquant", place)
		}
	}
}

// Une colonne « État » d'un tableau en cartes est marquée data-etat : sinon
// l'état se perd au milieu des valeurs sur téléphone.
func TestCartesColonneEtat(t *testing.T) {
	tableau := regexp.MustCompile(`(?s)<table[^>]*data-cartes[^>]*>.*?</thead>`)
	propre := regexp.MustCompile(`table-alertes|tab-so|tab-ct|table-audit|"parc"|table-attente|table-comptes`)
	vus := 0
	fichiers, err := filepath.Glob("gabarits/pages/*.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range append(fichiers, "gabarits/morceaux.html") {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range tableau.FindAllString(string(b), -1) {
			if propre.MatchString(x[:strings.Index(x, ">")]) {
				continue
			}
			vus++
			if strings.Contains(x, `<th>{{t "État"}}</th>`) {
				t.Errorf("%s : colonne État sans data-etat", f)
			}
		}
	}
	if vus < 30 {
		t.Fatalf("%d tableaux en cartes lus : motif à revoir", vus)
	}
}
