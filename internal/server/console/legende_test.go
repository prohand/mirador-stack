// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
)

// Légende remplie, et coupée quand elle est trop longue (SPEC § 312).
func TestLegendeBornee(t *testing.T) {
	appels := 0
	etiq := func(n string) string {
		appels++
		return map[string]string{"a": "nas", "b": strings.Repeat("é", 300)}[n]
	}
	for modele, att := range map[string]string{"": "défaut", "__auto": "défaut", "fixe": "fixe", "{{a}} · {{ a }}/{{x}}|": "nas · nas/|"} {
		if got := legende(modele, etiq, "défaut"); got != att {
			t.Errorf("%q : %q", modele, got)
		}
	}
	appels = 0
	got := legende(strings.Repeat("{{b}}", 100_000), etiq, "")
	if len(got) > legendeMax+3 || !utf8.ValidString(got) || !strings.HasSuffix(got, "…") || appels > 2 {
		t.Errorf("%d octets, %d appels", len(got), appels)
	}
	if got := legende(strings.Repeat("x", 5000), etiq, ""); len(got) != legendeMax+3 {
		t.Errorf("texte fixe : %d octets", len(got))
	}
}

// Résultats gardés bornés en octets.
func TestCacheRequetesOctets(t *testing.T) {
	x := cacheRequetes{tout: map[string]entreeRequete{}}
	res := func(octets int) (e entreeRequete) { // séries de 1 Mio au plus
		for ; octets > 0; octets -= 1 << 20 {
			e.ech = append(e.ech, alertes.Echantillon{Etiquettes: labels.FromStrings("a", strings.Repeat("x", min(octets, 1<<20)))})
		}
		return e
	}
	x.garder("trop gros", res(cacheOctetsMax/2+1))
	if len(x.tout) != 0 || x.octets != 0 {
		t.Error("résultat trop gros gardé")
	}
	for i := range 100 {
		x.garder(strings.Repeat("k", i+1), res(1<<20))
		somme := 0
		for _, e := range x.tout {
			somme += e.octets
		}
		if x.octets != somme || somme > cacheOctetsMax || len(x.tout) == 0 {
			t.Fatalf("tour %d : %d octets comptés, %d gardés", i, x.octets, somme)
		}
	}
	for range 3 { // même requête : remplacée, pas comptée deux fois
		x.garder("k", res(1000))
	}
	if x.tout["k"].octets > 1300 || x.octets > cacheOctetsMax {
		t.Error("remplacement mal compté")
	}
}
