// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Chaque icône demandée existe dans le sprite, et chaque nom de iconesPages
// est bien une page (SPEC § 622).
func TestIconesPagesConnues(t *testing.T) {
	sprite, err := os.ReadFile("gabarits/morceaux.html")
	if err != nil {
		t.Fatal(err)
	}
	for nom, icone := range iconesPages {
		if !strings.Contains(string(sprite), `<symbol id="i-`+icone+`"`) {
			t.Errorf("page %s : icône « %s » inconnue", nom, icone)
		}
		if _, err := os.Stat(filepath.Join("gabarits/pages", nom+".html")); err != nil {
			t.Errorf("iconesPages : « %s » n'est pas une page", nom)
		}
	}
}

// Une icône, et une seule, devant le titre de chaque page principale et de
// Réglages ; aucune sur la page de connexion.
func TestIconeDevantLeTitre(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	re := regexp.MustCompile(`<h1[^>]*><span class="ic-page" aria-hidden="true"><svg class="icone"><use href="#i-[a-z0-9-]+"`)
	for _, p := range []string{"/", "/alerts", "/machines", "/containers", "/rules", "/settings", "/settings/notifications", "/settings/retention",
		"/users", "/security", "/audit", "/account", "/inventory", "/updates", "/blocked-flows", "/crowdsec", "/page-qui-n-existe-pas"} {
		_, corps, _ := b.get(c, p)
		if n := strings.Count(corps, `class="ic-page"`); n != 1 || !re.MatchString(corps) {
			t.Errorf("%s : %d icône(s) de titre, 1 attendue devant le titre", p, n)
		}
	}
	if got := string(poserIconePage([]byte("<p>sans titre</p>"), "logs")); got != "<p>sans titre</p>" {
		t.Errorf("page sans titre modifiée : %s", got)
	}
	// Un tableau de bord qui a son icône garde la sienne, sans une deuxième (SPEC § 623).
	_, corps, _ := b.get(c, "/dashboards/serveurs-linux")
	if !strings.Contains(corps, `class="titre-icone grand"`) || strings.Contains(corps, `class="ic-page"`) {
		t.Error("tableau de bord : une seule icône attendue, la sienne")
	}
	if got := iconePage("connexion", Page{}); got != "" {
		t.Errorf("connexion : icône « %s », aucune attendue", got)
	}
}

// Onglets des flux bloqués : tout en haut et à la même place dans chaque vue
// (ils passaient sous les filtres dans « Mon réseau » et « Liste de blocage »).
func TestOngletsFluxEnHaut(t *testing.T) {
	g, err := os.ReadFile("gabarits/pages/flux.html")
	if err != nil {
		t.Fatal(err)
	}
	s := string(g)
	if n := strings.Count(s, "flux-onglets"); n != 1 {
		t.Fatalf("onglets des flux écrits %d fois : une seule, pour toutes les vues", n)
	}
	onglets, cases := strings.Index(s, "flux-onglets"), strings.Index(s, "flux-cases")
	if cases >= 0 && cases < onglets {
		t.Error("les chiffres passent avant les onglets")
	}
}
