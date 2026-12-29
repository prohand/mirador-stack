// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
)

// Plusieurs points acceptés ou reportés d'un coup (SPEC § 536) : chacun garde
// son titre ; un seul mal formé, et rien n'est écrit.
func TestLotCyber(t *testing.T) {
	titres, err := lotCyber([]string{"Clés SSH\tssh/pve1/a", "Ports\tport/pve1/22"})
	if err != nil || len(titres) != 2 || titres["ssh/pve1/a"] != "Clés SSH" || titres["port/pve1/22"] != "Ports" {
		t.Fatalf("lot : %v, %v", titres, err)
	}
	for quoi, cases := range map[string][]string{
		"sans tabulation": {"Clés SSH ssh/pve1/a"},
		"clé vide":        {"Clés SSH\t"},
		"clé trop longue": {"Clés SSH\t" + strings.Repeat("a", 201)},
		"titre trop long": {strings.Repeat("a", 301) + "\ta"},
		"trop de points":  make([]string, maxLotCyber+1),
		"un bon, un faux": {"Ports\tport/pve1/22", "faux"},
	} {
		if _, err := lotCyber(cases); err == nil {
			t.Errorf("%s : accepté", quoi)
		}
	}
}

func TestAccepterUnLot(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	jeton := b.csrf(c, "/cybersecurity")
	poster := func(action string, lot ...string) {
		t.Helper()
		b.post(c, "/cybersecurity", url.Values{"csrf": {jeton}, "action": {action}, "lot": lot})
	}
	lire := func() map[string]pointAccepte {
		var l []pointAccepte
		if _, err := lireJSONReglage(t.Context(), b.c.db, cleCyberAcceptes, &l); err != nil {
			t.Fatal(err)
		}
		m := map[string]pointAccepte{}
		for _, x := range l {
			m[x.Cle] = x
		}
		return m
	}
	poster("accepter", "Clés SSH\tssh/pve1/a", "Ports\tport/pve1/22")
	m := lire()
	if len(m) != 2 || m["ssh/pve1/a"].Texte != "Clés SSH" || m["port/pve1/22"].Texte != "Ports" || m["port/pve1/22"].Jusqu != 0 {
		t.Fatalf("acceptés : %+v", m)
	}
	poster("reporter", "Ports\tport/pve1/22")
	if m = lire(); len(m) != 2 || m["port/pve1/22"].Jusqu == 0 || m["ssh/pve1/a"].Jusqu != 0 {
		t.Fatalf("reporté : %+v", m)
	}
	poster("accepter", "Autre\tx/y", "faux")
	if m = lire(); len(m) != 2 {
		t.Fatalf("lot mal formé écrit : %+v", m)
	}
}

// Pages : ce qui a été rangé ne revient pas (SPEC § 536).
func TestPagesRangees(t *testing.T) {
	lire := func(f string) string {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	morceaux := lire("gabarits/morceaux.html")
	// Blocs repliés des alertes : un seul style, avec icône et nombre.
	for _, nom := range []string{"Ouvertes depuis longtemps", "En attente", "Masquées par une panne", "Prises en charge"} {
		if !regexp.MustCompile(`<details class="carte volet-alertes [^>]*><summary><h2>\{\{ic "[a-z-]+"\}\}\{\{t "` + nom + `"\}\}</h2> <span class="pastille">`).MatchString(morceaux) {
			t.Errorf("%s : pas le même titre que les autres blocs", nom)
		}
	}
	if strings.Contains(morceaux, `href="/rules/new">{{t "Nouvelle règle"}}`) {
		t.Error("« Nouvelle règle » est un bouton, pas un onglet")
	}
	css := lire("statique/mirador.css")
	for _, sel := range []string{".titre-partie-regles", ".int-famille h2", ".section-tableaux"} {
		if m := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(sel) + ` \{[^}]*\}`).FindString(css); m == "" || strings.Contains(m, "uppercase") {
			t.Errorf("%s : titre en majuscules (%q)", sel, m)
		}
	}
}
