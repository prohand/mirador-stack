// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"os"
	"strings"
	"testing"
)

// Harmonisation des pages (SPEC § 273) : phrase d'explication en info-bulle
// du titre, compteurs en pastilles d'une ligne, lignes compactes sur
// téléphone (Conteneurs, Audit, IPAM).
func TestHarmonisation273(t *testing.T) {
	lire := func(f string) string {
		g, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		return string(g)
	}
	pages := map[string][]string{
		"gabarits/pages/conteneurs.html": {`<h1 title="{{t "Tous les conteneurs Docker`, `class="kpis kpis-ct en-puces"`, `title="{{.Texte}}"`, `class="ct-etat"`, `class="ct-logs"`},
		"gabarits/pages/sondes.html":     {`<h1 title="{{t "La page répond-elle`, `class="resume-alertes en-puces rangee-defile"`},
		"gabarits/pages/services.html":   {`<h1 title="{{t "Ce qui fait marcher un service`, `class="kpis kpis-apps en-puces"`},
		"gabarits/pages/schema.html":     {`<h1 title="{{t "Dessiné tout seul`, `class="kpis kpis-serres en-puces"`},
		"gabarits/pages/ipam.html":       {`class="kpis kpis-serres en-puces"`, `<table class="ipam-reseaux" data-cartes="serrees"`},
		"gabarits/pages/audit.html":      {`class="nombre h-audit"`, `class="f-audit"`, `class="d-audit"`},
	}
	for f, attendus := range pages {
		g := lire(f)
		for _, a := range attendus {
			if !strings.Contains(g, a) {
				t.Errorf("%s : %q absent", f, a)
			}
		}
		// Plus de phrase d'explication en haut de page.
		if strings.Contains(g, `<p class="sous">{{t "Tous les conteneurs`) || strings.Contains(g, `<p class="sous">{{t "La page répond-elle`) ||
			strings.Contains(g, `<p class="sous">{{t "Ce qui fait marcher`) || strings.Contains(g, `<p>{{t "Dessiné tout seul`) {
			t.Errorf("%s : phrase d'explication encore affichée", f)
		}
	}
	css := lire("statique/mirador.css")
	for _, r := range []string{".kpis.en-puces { display: flex;", ".resume-alertes.en-puces .tuile {", "table.en-cartes.tab-ct[data-cartes] > tbody > tr { display: flex;",
		"table.en-cartes.table-audit > tbody > tr.ligne-audit { display: grid;"} {
		if !strings.Contains(css, r) {
			t.Errorf("CSS : %q absent", r)
		}
	}
	// Page rendue : sondes et audit.
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	if _, p, _ := b.get(c, "/probes"); !strings.Contains(p, `<h1 title="La page répond-elle`) {
		t.Error("/probes : titre sans info-bulle")
	}
}
