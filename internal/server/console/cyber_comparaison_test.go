// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
)

// Hier comparé aux jours d'avant (SPEC § 364) : aujourd'hui, pas fini, n'est
// pas compté ; les jours vides d'avant la première mesure non plus.
func TestCourbeDeComparaison(t *testing.T) {
	m := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	jours := func(ns ...int64) map[string]int64 { // le dernier : aujourd'hui
		out := map[string]int64{}
		for i, n := range ns {
			out[m.AddDate(0, 0, i-len(ns)+1).Format(time.DateOnly)] = n
		}
		return out
	}
	for _, x := range []struct {
		nom         string
		l           map[string]int64
		total, hier int
		compare     bool
		ecart       int
		forte       bool
	}{
		{"semaine pleine", jours(100, 100, 100, 100, 100, 110, 20), 630, 110, true, 10, false},
		{"pic", jours(100, 100, 100, 100, 100, 300, 5), 805, 300, true, 200, true},
		{"installée il y a 4 jours, le soir", jours(5, 100, 80, 20), 205, 80, true, -20, false},
		{"installée avant-hier", jours(5, 80, 20), 105, 80, false, 0, false},
		{"installée hier", jours(80, 20), 100, 80, false, 0, false},
		{"rien hier", jours(9, 50, 0, 0), 59, 0, true, -100, false},
		{"rien", nil, 0, 0, false, 0, false},
	} {
		k := courbeDe(x.l, m)
		if k.Total != x.total || k.Hier != x.hier || k.Compare != x.compare || k.Ecart != x.ecart || k.Forte() != x.forte {
			t.Errorf("%s : %+v", x.nom, k)
		}
	}
}

// La phrase affichée : écart avec son signe, en orange à partir de +50 %.
func TestPhraseComparaison(t *testing.T) {
	for l, voulu := range map[i18n.Langue]string{
		i18n.FR: `<small class="texte-attention">(+200 % par rapport aux jours d'avant)</small>`,
		i18n.EN: `<small class="texte-attention">(+200 % compared with the days before)</small>`,
	} {
		g, err := chargerGabarits(l)
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		k := courbeCyber{Total: 800, Hier: 300, Compare: true, Ecart: 200}
		page, err := g.page("cyber")
		if err != nil {
			t.Fatal(err)
		}
		if err := page.ExecuteTemplate(&b, "cyber-compare", map[string]any{"K": k, "Titre": "Essai"}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(b.String(), voulu) {
			t.Errorf("%s : %s", l, b.String())
		}
	}
}
