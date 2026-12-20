// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// Sondes pas encore essayées (SPEC § 249.12) : comptées dans leur propre
// case, jamais dans « OK » ; leur groupe ne dit pas « Tout va bien ».
func TestSondesSansEssai249(t *testing.T) {
	b := nouveauBanc(t)
	s := func(sonde, nom string, v float64) serieTest {
		return serieTest{[]string{"__name__", nom, "instance", "mirador-server", "job", "sondes", "sonde", sonde}, constante(v)}
	}
	b.metriquesSimulees(t, []serieTest{
		s("Vaultwarden", "mirador_sonde_succes", 1), s("Vaultwarden", "mirador_sonde_duree_secondes", 0.041), s("Vaultwarden", "mirador_sonde_lente", 0),
	})
	cl, secret := b.premierAdmin("admin", mdpAdmin)
	for _, v := range []url.Values{
		{"nom": {"Vaultwarden"}, "type": {"http"}, "cible": {"https://pass.exemple.fr/alive"}, "depuis": {"serveur"}},
		{"nom": {"Neuve"}, "type": {"http"}, "cible": {"https://neuve.exemple.fr/"}, "depuis": {"serveur"}},
	} {
		v.Set("csrf", b.csrf(cl, "/probes"))
		v.Set("action", "ajouter")
		v.Set("code", b.code(secret))
		b.post(cl, "/probes", v)
		b.h.avancer(31 * time.Second) // code TOTP suivant (anti-rejeu)
	}
	_, corps, _ := b.get(cl, "/probes?vue=machine")
	for _, attendu := range []string{"<small>Pas encore essayées</small><b>1</b>", "<small>OK</small><b>1</b>",
		`class="tuile critique zero"`, `<span class="pastille">En attente du 1er essai</span>`, `<span class="pastille ok">Tout va bien</span>`,
		`data-envoi-frappe`, `<noscript><button class="secondaire petit">Filtrer</button></noscript>`, `class="lien-danger"`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page Sondes : %q absent", attendu)
		}
	}
}

// Fiche machine (SPEC § 249.5) : le nom ne porte que l'état ; les actions
// à faire sont sur leur propre ligne. Page Machines (§ 249.8) : recherche
// dès la frappe, « Filtrer » seulement sans JavaScript. Alertes (§ 249.7) :
// cases à zéro neutres.
func TestRetouches249(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/machines/web1")
	i, j := strings.Index(corps, "<h1>"), strings.Index(corps, "</h1>")
	if i < 0 || j < i || strings.Contains(corps[i:j], "à valider") || strings.Contains(corps[i:j], "paquet") {
		t.Errorf("titre de la fiche : seulement le nom et l'état attendus, vu %q", corps[i:max(i, j)])
	}
	_, corps, _ = b.get(c, "/machines")
	for _, attendu := range []string{`data-envoi-frappe`, `<span class="affichage-machines">`, `<span class="saut-ligne" aria-hidden="true"></span>`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page Machines : %q absent", attendu)
		}
	}
	if strings.Contains(corps, `</label><button class="secondaire">Filtrer</button>`) {
		t.Error("page Machines : « Filtrer » doit être dans <noscript>")
	}
	_, corps, _ = b.get(c, "/alerts")
	for _, attendu := range []string{`class="tuile critique zero"`, `class="tuile avert zero"`, `class="tuile info zero"`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page Alertes : %q absent", attendu)
		}
	}
	// Feuille de style : règles des retouches présentes (une seule fois).
	css, err := os.ReadFile("statique/mirador.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, regle := range []string{".seul-tel { display: none; }", ".resume-alertes .tuile.zero {", ".tuile-machine.point-erreur { background: var(--carte);",
		"details.attente-alertes:not([open]) {", "button.lien-danger { background: none;", ".titre-page .actions > .plus-actions { display: none; }"} {
		if n := strings.Count(string(css), regle); n != 1 {
			t.Errorf("mirador.css : %q trouvé %d fois", regle, n)
		}
	}
}
