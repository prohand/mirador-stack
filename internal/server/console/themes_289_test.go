// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"io/fs"
	"strings"
	"testing"
)

// TestThemes289 : défauts relevés sur les pages affichées, dans les quatre
// apparences (SPEC § 289) : textes rendus pâles par transparence, blanc posé
// sur une couleur claire la nuit, détail d'une sauvegarde qui élargit le tableau.
func TestThemes289(t *testing.T) {
	brut, err := fs.ReadFile(fichiers, "statique/mirador.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(brut)
	for _, r := range []string{
		`.bp-sources a.actif b { background: var(--accent); color: var(--sur-accent); }`,
		`.table-taches > tbody > tr > td:first-child { min-width: 22em; }`,
		`.filtre-regles a.vide { color: var(--pale); }`,
		`.liste-sante .l.eteint { color: var(--doux); }`,
	} {
		if !strings.Contains(css, r) {
			t.Errorf("règle absente : %s", r)
		}
	}
	for _, r := range []string{
		`background: var(--accent); color: #fff`,
		`.cal-jour.hors { opacity`,
		`.filtre-regles a.vide { opacity`,
		`.segment a.vide { opacity`,
		`.l.eteint { opacity`,
		`.prises-alertes { opacity`,
	} {
		if strings.Contains(css, r) {
			t.Errorf("règle peu lisible de retour : %s", r)
		}
	}
	// Couleurs des logs (celles de l'apparence si elle les change) sur ses
	// fonds de jour.
	logs := blocCSS(t, css, ":root { --lg-ip")
	clair := fusion(blocCSS(t, css, ":root {"), logs)
	for _, a := range []string{"", "ardoise", "sobre", "editorial", "boreal", "terminal", "prune", "encre"} {
		v := clair
		if a != "" {
			v = fusion(clair, blocCSS(t, css, `:root[data-apparence="`+a+`"] {`))
		}
		for _, k := range []string{"lg-num", "lg-cle", "lg-pale", "lg-ok"} {
			for _, fond := range []string{"carte", "survol"} {
				if r := rapportContraste(v[k], v[fond]); r < 4.5 {
					t.Errorf("%q : --%s sur --%s : %.2f:1, 4,5:1 au moins", a, k, fond, r)
				}
			}
		}
	}
}
