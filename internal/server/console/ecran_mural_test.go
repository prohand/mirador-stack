// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strings"
	"testing"
	"time"
)

// Écran mural (SPEC § 235) : une machine muette n'affiche plus ses dernières
// mesures (périmées) mais depuis quand elle se tait ; le bandeau ne dit plus
// « Tout va bien » ; un équipement sans mesure n'a pas de ligne « CPU — ».
func TestEcranMuralMuette(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	for nom, vu := range map[string]time.Time{"web1": m, "nas": m.Add(-20 * time.Minute)} {
		if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, type, site, cree_le, vu_le) VALUES (?, 'approuvee', 'agent', 'maison', 1, ?)`, nom, vu.Unix()); err != nil {
			t.Fatal(err)
		}
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/wall")
	if strings.Contains(corps, "Tout va bien") {
		t.Error("« Tout va bien » avec une machine muette")
	}
	for _, attendu := range []string{`class="mur-general erreur"`, "1 machine ne répond plus",
		`<section class="mur-machines mur-a-regarder"><div class="mur-machine etat-muette">`, "Muette depuis ", `<span class="mur-lieu">maison</span>`,
		`<i>1 muette</i>`, `<section class="mur-machines mur-saines"><div class="mur-machine etat-ok">`,
		`<p class="mur-saines-resume"><b>1</b> machine sans souci</p>`, `data-mur-reste data-txt="… %d de plus (%d en tout)" hidden`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("écran mural : %q absent", attendu)
		}
	}
	// Aucune mesure (pas de série) : pas de jauges du tout.
	if strings.Contains(corps, `class="mur-jauges"`) {
		t.Error("jauges sans aucune mesure")
	}
	// La muette passe avant celle qui va bien.
	if strings.Index(corps, `<b class="mur-nom">nas</b>`) > strings.Index(corps, `<b class="mur-nom">web1</b>`) {
		t.Error("machine muette pas en premier")
	}
}

// Ordre naturel des noms sur le mur (SPEC § 235.7).
func TestComparerNaturel(t *testing.T) {
	ordre := []string{"a", "srv-2", "SRV-9", "srv-10", "srv-010b", "srv-100", "srv-100a", "srvb", "web1"}
	for i := 0; i+1 < len(ordre); i++ {
		if comparerNaturel(ordre[i], ordre[i+1]) >= 0 || comparerNaturel(ordre[i+1], ordre[i]) <= 0 {
			t.Errorf("%q devrait venir avant %q", ordre[i], ordre[i+1])
		}
	}
	if comparerNaturel("srv-07", "srv-7") != 0 || comparerNaturel("Nas", "nas") != 0 {
		t.Error("égalité attendue")
	}
}
