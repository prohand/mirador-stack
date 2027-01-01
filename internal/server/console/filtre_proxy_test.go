// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strings"
	"testing"
)

// TestBilanFiltreProxy : « Adresses déjà filtrées par le proxy » cochée,
// liste vide : le bilan ne demande plus de limiter les adresses (SPEC § 162).
func TestBilanFiltreProxy(t *testing.T) {
	cherche := func(s Securite) pointBilan {
		t.Helper()
		for _, p := range bilanSecurite(s, nil, -1) {
			if p.Lien == "#acces" || strings.Contains(p.Texte, "adresses autorisées") {
				return p
			}
		}
		t.Fatal("ligne des adresses absente")
		return pointBilan{}
	}
	if p := cherche(Securite{}); p.OK || !strings.Contains(p.Texte, "ouverte à toutes les adresses") {
		t.Errorf("liste vide, pas de proxy déclaré : %+v", p)
	}
	if p := cherche(Securite{FiltreProxy: true}); !p.OK || !strings.Contains(p.Texte, "filtrées par le proxy") {
		t.Errorf("proxy déclaré : %+v", p)
	}
	if p := cherche(Securite{IPs: "203.0.113.0/24", FiltreProxy: true}); !p.OK || !strings.Contains(p.Texte, "limitée aux adresses autorisées") {
		t.Errorf("liste remplie : %+v", p)
	}
}
