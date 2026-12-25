// SPDX-License-Identifier: GPL-3.0-or-later

package checks

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
)

// Revue du 25/12, n° 31 : des checks retirés puis remis avec le même texte
// repartent ensemble. Avant, ils étaient oubliés et un seul repartait par
// heure.
func TestContientRemisRepart(t *testing.T) {
	fichier := filepath.Join(t.TempDir(), "checks-contient.json")
	chk := func(nom, texte string) config.Check {
		return config.Check{Type: "http", Nom: nom, Cible: "http://192.0.2.10/", Contient: texte}
	}
	h := time.Unix(1_800_000_000, 0)
	passer := func(h time.Time, checks ...config.Check) (textes []string, revoir time.Time) {
		m := &Moteur{checks: checks, opt: Options{FichierContient: fichier}}
		m.appliquerContient(h) // relu sur disque à chaque fois, comme après un redémarrage
		for i, c := range m.eff {
			if m.actifs[i] {
				textes = append(textes, c.Contient)
			}
		}
		return textes, m.revoir
	}
	tous := []config.Check{chk("a", "x"), chk("b", "y"), chk("c", "z")}
	passer(h, tous...)
	passer(h.Add(48 * time.Hour))
	if l, revoir := passer(h.Add(49*time.Hour), tous...); fmt.Sprint(l) != "[x y z]" || !revoir.IsZero() {
		t.Fatalf("reprise : %v (revoir %v)", l, revoir)
	}

	// Garde intacte : la reprise avec d'autres textes ne pose qu'une question
	// nouvelle ; les autres checks gardent l'ancien texte.
	passer(h.Add(50 * time.Hour))
	if l, revoir := passer(h.Add(51*time.Hour), chk("a", "x2"), chk("b", "y2"), chk("d", "w")); fmt.Sprint(l) != "[x2 y]" || revoir.IsZero() {
		t.Fatalf("textes changés à la reprise : %v (revoir %v)", l, revoir)
	}
	// Alterner des retraits et des remises n'avance rien.
	passer(h.Add(51*time.Hour + 5*time.Minute))
	if l, _ := passer(h.Add(51*time.Hour+10*time.Minute), chk("a", "x3"), chk("b", "y3")); fmt.Sprint(l) != "[x2 y]" {
		t.Fatalf("texte nouveau accepté avant l'heure : %v", l)
	}
	// Oublié après 30 jours : compte comme nouveau.
	passer(h.Add(52 * time.Hour))
	tard := h.Add(52*time.Hour + 31*24*time.Hour)
	if l, _ := passer(tard, chk("a", "x2"), chk("b", "y")); fmt.Sprint(l) != "[x2]" {
		t.Fatalf("après 31 jours : %v", l)
	}
}
