// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"regexp"
	"testing"
)

// Tableaux vides de la page d'une machine (SPEC § 192) : ceux dont la liste
// vide veut dire « absent » (Docker, pare-feu) sont regroupés comme les
// courbes sans données ; ceux dont la liste vide veut dire « tout va bien »
// (unités en échec) restent affichés.
func TestTableauxVidesRegroupes(t *testing.T) {
	b := nouveauBanc(t)
	b.metriquesSimulees(t, []serieTest{
		{[]string{"__name__", "node_cpu_seconds_total", "instance", "web1", "cpu", "0", "mode", "idle"}, func(k int) float64 { return float64(k) * 25 }},
	})
	b.machinesApprouvees(t, "web1")
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(cl, "/machines/web1")
	classe := func(titre string) string {
		m := regexp.MustCompile(`<section class="([^"]*)"[^>]*>\s*<h2>(?:<span class="ic-bloc.*?</span>)?` + regexp.QuoteMeta(titre) + `</h2>`).FindStringSubmatch(corps)
		if m == nil {
			t.Fatalf("panneau %q introuvable", titre)
		}
		return m[1]
	}
	for _, titre := range []string{"État des conteneurs", "Consommation des conteneurs", "Pare-feu : INPUT en DROP"} {
		if c := classe(titre); !regexp.MustCompile(`\bpanneau-vide\b`).MatchString(c) {
			t.Errorf("%q vide sans la classe panneau-vide : %q", titre, c)
		}
	}
	for _, titre := range []string{"Unités en échec", "Actives au démarrage, arrêtés"} {
		if c := classe(titre); regexp.MustCompile(`\bpanneau-vide\b`).MatchString(c) {
			t.Errorf("%q (liste vide = tout va bien) ne doit pas être regroupé : %q", titre, c)
		}
	}
}
