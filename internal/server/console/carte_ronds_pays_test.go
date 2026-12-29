// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"math"
	"testing"

	"mirador-stack/internal/i18n"
)

// TestRondsDesPays (SPEC § 539) : Flux bloqués et Trafic web. Avant, les ronds
// d'Europe se couvraient et le Canada était montré dans l'Arctique.
func TestRondsDesPays(t *testing.T) {
	par := map[string]int{"US": 59, "GB": 33, "FR": 90, "DE": 44, "NL": 30, "PL": 22, "ES": 9, "BG": 7, "IT": 5, "SE": 4, "CH": 3,
		"CA": 6, "RU": 12, "CN": 8, "BR": 5, "IN": 4, "MX": 2, "": 50, "autres": 70}
	lien := func(code string) string { return "?pays=" + code }
	r := rondsDesPays(i18n.FR, par, centresPays["FR"], lien)
	if len(r.Monde) != rondsMonde || len(r.Europe) != rondsDEurope || !r.MaisonZoom {
		t.Fatalf("%d ronds sur la carte, %d dans le zoom, maison dans le zoom : %v", len(r.Monde), len(r.Europe), r.MaisonZoom)
	}
	for nom, l := range map[string][]rondCarte{"carte": r.Monde, "zoom": r.Europe} {
		for i, a := range l {
			if dansEurope([2]float64{a.X, a.Y}) != (nom == "zoom") || a.Lien != "?pays="+a.Code || a.Titre == "" {
				t.Errorf("%s : %+v", nom, a)
			}
			for _, b := range l[i+1:] {
				if math.Hypot(a.X-b.X, a.Y-b.Y) < a.R+b.R-.1 {
					t.Errorf("%s : %s et %s se couvrent", nom, a.Code, b.Code)
				}
			}
		}
	}
	if r.Europe[0].Code != "FR" || r.Monde[0].Code != "US" || r.Monde[0].Texte != "59" || r.Monde[0].Police == 0 {
		t.Errorf("premiers : %+v, %+v", r.Europe[0], r.Monde[0])
	}
	if ca, _ := centreRond("CA"); ca[1] < 90 { // 90 : à peu près le 60e parallèle
		t.Errorf("Canada trop au nord : %v", ca)
	}
	if v := rondsDesPays(i18n.FR, nil, centresPays["US"], lien); len(v.Monde)+len(v.Europe) != 0 || v.MaisonZoom {
		t.Errorf("rien à montrer : %+v", v)
	}
}
