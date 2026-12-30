// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"net/url"
	"os"
	"runtime"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Coût du sélecteur de machines (SPEC § 216) sur 2 000 et 5 000 machines
// (20 sites, 50 groupes) : taille et temps des pages qui choisissent des
// machines, et de la recherche. Lancé à la main : MIRADOR_MESURE=1.
func TestCoutChoixMachines(t *testing.T) {
	if os.Getenv("MIRADOR_MESURE") == "" {
		t.Skip("mesure : MIRADOR_MESURE=1")
	}
	for _, n := range []int{2000, 5000} {
		b := nouveauBanc(t)
		cl, secret := b.premierAdmin("admin", mdpAdmin)
		tx, _ := b.db.Begin()
		for i := range n {
			if _, err := tx.Exec(`INSERT INTO machines(nom, statut, type, site, groupe, cree_le, vu_le) VALUES (?, 'approuvee', 'agent', ?, ?, 1, 1)`,
				fmt.Sprintf("srv%05d", i), fmt.Sprintf("site%02d", i%20), fmt.Sprintf("groupe%02d", i%50)); err != nil {
				t.Fatal(err)
			}
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		// Une exclusion de 200 machines (le maximum) (pire cas d'une page avec puces) et
		// une maintenance par site.
		regle := "DisqueTest"
		if _, err := alertes.Enregistrer(t.Context(), b.c.db, []alertes.Regle{{Nom: regle, Groupe: "disques", Expr: `disque > 90`,
			Gravite: "warning", Active: true}}, "test", b.h.maintenant()); err != nil {
			t.Fatal(err)
		}
		var exclues []string
		for i := range 200 {
			exclues = append(exclues, fmt.Sprintf("srv%05d", i))
		}
		if err := alertes.ReglerSauf(t.Context(), b.db, regle, exclues, "test", b.h.maintenant()); err != nil {
			t.Fatalf("exclusions : %v", err)
		}
		csrf := b.csrf(cl, "/mute")
		b.post(cl, "/mute", url.Values{"csrf": {csrf}, "action": {"maintenance"}, "mode_cible": {"simple"}, "c_machines": {"site:site01"},
			"repeter": {"jour"}, "de": {"02:00"}, "a": {"03:00"}, "code": {b.code(secret)}})
		// Silence sur un site (dépliés : n/20 machines) : temps du POST.
		t0 := time.Now()
		b.post(cl, "/mute", url.Values{"csrf": {csrf}, "action": {"silence"}, "mode_cible": {"simple"}, "c_machines": {"site:site02"}, "duree": {"1h"}})
		t.Logf("%d machines — silence sur un site (%d machines dépliées) : %v", n, n/20, time.Since(t0).Round(time.Microsecond))
		for _, page := range []string{"/mute", "/mute?modifier=maintenance:1", "/settings/sites?liste=sites&machines=site03",
			"/rules/except/" + url.PathEscape(regle), "/rules/new?type=cpu", "/security", "/settings/notifications",
			"/data/machine-search?q=", "/data/machine-search?q=srv01&site=site01", "/data/machine-search?groupe=groupe07"} {
			const tours = 10
			var m0, m1 runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&m0)
			t0 := time.Now()
			var taille int
			for range tours {
				code, corps, _ := b.get(cl, page)
				if code != 200 {
					t.Fatalf("%s : %d", page, code)
				}
				taille = len(corps)
			}
			d := time.Since(t0) / tours
			runtime.ReadMemStats(&m1)
			t.Logf("%d machines — %-48s %7.1f Kio  %8v  %6.1f Mio alloués/requête", n, page, float64(taille)/1024,
				d.Round(time.Microsecond), float64(m1.TotalAlloc-m0.TotalAlloc)/tours/(1<<20))
		}
	}
}
