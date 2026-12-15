// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"net/http"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Compteurs du menu à jour sans recharger la page (SPEC § 221) : le JSON
// suit les mêmes calculs que la page, ne prolonge pas la session, et la
// barre du bas porte la clé de chaque raccourci.
func TestCompteursMenu(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	lire := func() (int, map[string]compteurMenu, http.Header) {
		t.Helper()
		resp, corps := b.getAvec(c, cheminCompteursMenu, "X-Requested-With", "mirador")
		var cs map[string]compteurMenu
		if resp.StatusCode == http.StatusOK {
			if err := json.Unmarshal(corps, &cs); err != nil {
				t.Fatalf("JSON illisible : %v (%s)", err, corps)
			}
		}
		return resp.StatusCode, cs, resp.Header
	}

	// Page affichée : pas de compteur « Santé ». Puis un service de mirador
	// passe à regarder : le JSON le dit, sans recharger la page.
	_, corps, _ := b.get(c, "/settings")
	if !strings.Contains(corps, `data-cle-bas="accueil"`) {
		t.Error("barre du bas : data-cle-bas absent")
	}
	b.c.sante.mu.Lock()
	b.c.sante.nb = 3
	b.c.sante.mu.Unlock()
	code, cs, h := lire()
	if code != http.StatusOK {
		t.Fatalf("GET %s : %d", cheminCompteursMenu, code)
	}
	if h.Get("Cache-Control") != "no-store" || !strings.HasPrefix(h.Get("Content-Type"), "application/json") {
		t.Errorf("en-têtes : %v", h)
	}
	if s := cs["sante"]; s.N != 3 || s.Classe != "attention" || s.Aide == "" {
		t.Errorf("compteur santé : %+v", s)
	}
	for _, cle := range clesCompteurs {
		if _, ok := cs[cle]; !ok {
			t.Errorf("compteur %q absent", cle)
		}
	}
	// Même chose que la page rechargée.
	if _, corps, _ = b.get(c, "/settings"); !strings.Contains(corps, `title="Services de mirador à regarder">3</span>`) {
		t.Error("compteur santé absent de la page rechargée")
	}

	// Requête de fond : ne compte pas comme une activité. Inactivité
	// réglée à 30 min : à 20 min la page répond, à 40 min (sans autre
	// action) la session est finie.
	b.h.avancer(20 * time.Minute)
	if code, _, _ = lire(); code != http.StatusOK {
		t.Fatalf("à 20 min : %d", code)
	}
	b.h.avancer(20 * time.Minute)
	if code, _, _ = lire(); code != http.StatusUnauthorized {
		t.Fatalf("à 40 min sans activité : %d, 401 attendu (la requête de fond a prolongé la session)", code)
	}
}

// Une vraie page prolonge toujours la session (contrôle du test ci-dessus).
func TestCompteursMenuPageProlonge(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	b.h.avancer(20 * time.Minute)
	if code, _, _ := b.get(c, "/settings"); code != http.StatusOK {
		t.Fatalf("page à 20 min : %d", code)
	}
	b.h.avancer(20 * time.Minute)
	if resp, _ := b.getAvec(c, cheminCompteursMenu, "X-Requested-With", "mirador"); resp.StatusCode != http.StatusOK {
		t.Fatalf("à 40 min, page vue à 20 min : %d", resp.StatusCode)
	}
}

// Server-Timing (SPEC § 221) : durée du calcul de la page, rien d'autre.
func TestServerTimingPage(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, _, h := b.get(c, "/settings")
	st := h.Get("Server-Timing")
	if !strings.HasPrefix(st, `page;desc="calcul";dur=`) {
		t.Fatalf("Server-Timing : %q", st)
	}
}

// Changement de page en fondu (SPEC § 221) : déclaré dans la feuille de
// style, coupé si le système demande moins d'animations.
func TestTransitionPages(t *testing.T) {
	css, err := os.ReadFile("statique/mirador.css")
	if err != nil {
		t.Fatal(err)
	}
	s := string(css)
	for _, attendu := range []string{
		"@view-transition { navigation: auto; }",
		"@media (prefers-reduced-motion: reduce) { @view-transition { navigation: none; } }",
		"view-transition-name: barre;",
	} {
		if !strings.Contains(s, attendu) {
			t.Errorf("mirador.css : %q absent", attendu)
		}
	}
}

// TestCoutCompteursMenu (MIRADOR_MESURE=1) : coût d'une relecture des
// compteurs, requête HTTPS complète du banc (session, JSON) comprise.
func TestCoutCompteursMenu(t *testing.T) {
	if os.Getenv("MIRADOR_MESURE") == "" {
		t.Skip("MIRADOR_MESURE non défini")
	}
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	const n = 2000
	var ms0, ms1 runtime.MemStats
	runtime.ReadMemStats(&ms0)
	debut := time.Now()
	for range n {
		if resp, _ := b.getAvec(c, cheminCompteursMenu, "X-Requested-With", "mirador"); resp.StatusCode != http.StatusOK {
			t.Fatalf("code %d", resp.StatusCode)
		}
	}
	d := time.Since(debut)
	runtime.ReadMemStats(&ms1)
	t.Logf("%d relectures : %v chacune (client compris), %d Ko alloués chacune", n, d/n, (ms1.TotalAlloc-ms0.TotalAlloc)/n/1024)
}
