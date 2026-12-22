// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"io/fs"
	"strings"
	"testing"
)

// TestImpression293 : impression et export en PDF lisibles depuis tous les
// thèmes, même la nuit (SPEC § 293).
func TestImpression293(t *testing.T) {
	brut, err := fs.ReadFile(fichiers, "statique/mirador.css")
	if err != nil {
		t.Fatal(err)
	}
	_, impr, ok := strings.Cut(string(brut), "/* --- Impression (SPEC § 182")
	if !ok {
		t.Fatal("bloc d'impression introuvable")
	}
	impr, _, _ = strings.Cut(impr, "\n}\n")
	for _, r := range []string{
		":root:root:root:root {",                    // plus fort que les apparences
		"print-color-adjust: exact;",                // barres et jauges imprimées
		"form.objectif-dispo { display: inline",     // objectif de disponibilité écrit
		"main .defile > table { font-size: 11px; }", // tableaux larges dans la page
	} {
		if !strings.Contains(impr, r) {
			t.Errorf("règle d'impression absente : %s", r)
		}
	}
	js, err := fs.ReadFile(fichiers, "statique/js/09-theme-help.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{`addEventListener("beforeprint"`, `addEventListener("afterprint"`} {
		if !strings.Contains(string(js), r) {
			t.Errorf("script : %s absent", r)
		}
	}
	for _, r := range []string{
		".table-elements .lien-elt { white-space: normal; overflow-wrap: anywhere; }",
		".barre :is(.groupe-bascule, .deplier-sous, .replier):focus-visible { outline-color: var(--menu-texte); }",
	} {
		if !strings.Contains(string(brut), r) {
			t.Errorf("règle absente : %s", r)
		}
	}
}
