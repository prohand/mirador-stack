// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"io/fs"
	"strings"
	"testing"
)

// TestPresentation594 : les pages faites autrement que les autres ont
// rejoint la présentation commune (SPEC § 594).
func TestPresentation594(t *testing.T) {
	lire := func(f string) string {
		g, err := fs.ReadFile(fichiers, f)
		if err != nil {
			t.Fatal(err)
		}
		return string(g)
	}
	for page, attendus := range map[string][]string{
		"bases":       {`class="kpis kpis-bases"`, ` kpi-erreur{{else if $d.NbAttention}} kpi-attention`, `<a class="kpi" href="#docker">`},
		"inventaire":  {`data-envoi-frappe><noscript>`, `data-zone-recherche="export"`, `data-zone-recherche="liste"`, `name="heure"`},
		"maj-systeme": {`data-envoi-frappe><noscript>`, `data-zone-recherche="cases"`, `data-zone-recherche="liste"`},
		"mail":        {`<button class="secondaire"`},
		"crowdsec":    {`<button class="secondaire">{{template "texte-relire"}}`},
		"tunnels":     {`<a class="bouton" href="#ajouter">`, `<details class="carte" id="ajouter"{{if not $d.Serveurs}} open{{end}}>`},
	} {
		g := lire("gabarits/pages/" + page + ".html")
		for _, a := range attendus {
			if !strings.Contains(g, a) {
				t.Errorf("%s : %q absent", page, a)
			}
		}
	}
	// « Relire maintenant » : un seul bouton pour toutes les pages.
	pages, err := fs.Glob(fichiers, "gabarits/pages/*.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pages {
		if strings.Contains(lire(p), `{{t "Relire maintenant"}}</button>`) {
			t.Errorf("%s : prendre {{template \"texte-relire\"}}", p)
		}
	}
	css := lire("statique/mirador.css")
	for _, r := range []string{
		`.filtres-maj a.actif { border-color: var(--accent); box-shadow: inset`, // filtre choisi : entouré
		`.mail-groupe a[aria-current] { box-shadow: inset`,
		`main .bp-kpis:not(.edition-accueil .kpis):not(.bpd-kpis) > .kpi.bp-recu::before`, // pastilles au téléphone
	} {
		if !strings.Contains(css, r) {
			t.Errorf("règle absente : %s", r)
		}
	}
}
