// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"html/template"
	"strings"
	"testing"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/auth"
)

func TestAvecFiches(t *testing.T) {
	lien := func(ip, texte string) string {
		return `<a class="fiche-ip" href="/address?ip=` + strings.ReplaceAll(ip, ":", "%3A") + `">` + texte + `</a>`
	}
	seul := func(ip string) string { return lien(ip, ip) }
	for entree, attendu := range map[string]string{
		"":                                    "",
		"SSH : 203.0.113.18 est entrée":       "SSH : " + seul("203.0.113.18") + " est entrée",
		"203.0.113.1, 198.51.100.2.":          seul("203.0.113.1") + ", " + seul("198.51.100.2") + ".",
		"client=box[203.0.113.4]:25":          "client=box[" + seul("203.0.113.4") + "]:25",
		"203.0.113.4:443":                     seul("203.0.113.4") + ":443",
		"http://203.0.113.4:8080/":            "http://" + seul("203.0.113.4") + ":8080/",
		"198.51.100.24:from":                  seul("198.51.100.24") + ":from",
		"depuis 2001:db8::1: refusé":          "depuis " + seul("2001:db8::1") + ": refusé",
		"[2001:DB8::1]:443":                   "[" + lien("2001:db8::1", "2001:DB8::1") + "]:443",
		"SRC=203.0.113.9":                     "SRC=" + seul("203.0.113.9"),
		"192.168.1.60 → 203.0.113.66 tcp/443": "192.168.1.60 → " + seul("203.0.113.66") + " tcp/443",
		// Pas d'adresse d'Internet : rien ne change.
		"10.0.0.1, 127.0.0.1, 100.64.0.1, 169.254.1.1, 172.16.0.1": "10.0.0.1, 127.0.0.1, 100.64.0.1, 169.254.1.1, 172.16.0.1",
		"fd00::20 et fe80::1, ::1":                                 "fd00::20 et fe80::1, ::1",
		"255.255.255.255 224.0.0.1 0.0.0.0":                        "255.255.255.255 224.0.0.1 0.0.0.0",
		"203.0.113.0/24, 2001:db8::/48":                            "203.0.113.0/24, 2001:db8::/48",
		"bc:24:11:00:00:04 à 11:21:47":                             "bc:24:11:00:00:04 à 11:21:47",
		"999.1.1.1 et 1.2.3.4.5":                                   "999.1.1.1 et 1.2.3.4.5",
		// Numéros de version.
		"v1.2.3.4, 9.18.1.2-1ubuntu, lib-1.2.3.4": "v1.2.3.4, 9.18.1.2-1ubuntu, lib-1.2.3.4",
		// Toujours échappé.
		`<b>"203.0.113.1"`:  `&lt;b&gt;&#34;` + seul("203.0.113.1") + `&#34;`,
		classeFiche + `">x`: `&lt;a class=&#34;fiche-ip&#34;&gt;x`,
	} {
		if s := string(avecFiches(entree)); s != attendu {
			t.Errorf("%q\n reçu    %s\n attendu %s", entree, s, attendu)
		}
	}
	if s := avecFiches(template.HTML("a &amp; 203.0.113.1")); s != template.HTML("a &amp; "+seul("203.0.113.1")) {
		t.Errorf("texte déjà échappé : %s", s)
	}
	if s := avecFiches(template.HTML(`<b title="203.0.113.1">x</b>`)); strings.Contains(string(s), "fiche-ip") {
		t.Errorf("balises touchées : %s", s)
	}
	if s := string(coupeOuFiche("site.example.org")); !strings.Contains(s, "<wbr>") {
		t.Errorf("points de coupure perdus : %s", s)
	}
	if s := string(coupeOuFiche("203.0.113.1:22")); s != seul("203.0.113.1")+":22" {
		t.Errorf("sonde : %s", s)
	}
}

func TestFicheDe(t *testing.T) {
	s := string(ficheDe(i18n.EN, "Attack from 198.51.100.77"))
	if !strings.Contains(s, `href="/address?ip=198.51.100.77"`) || !strings.Contains(s, `aria-label="Details of address 198.51.100.77"`) {
		t.Errorf("icône : %s", s)
	}
	if s := ficheDe(i18n.FR, "depuis 192.168.1.4"); s != "" {
		t.Errorf("adresse locale : %s", s)
	}
}

// Fiche réservée aux administrateurs : aucun lien vers elle pour les autres,
// même si la page oublie de dire qui la regarde.
func TestSansFiches(t *testing.T) {
	page := `<p>` + string(avecFiches("de 203.0.113.1 à 203.0.113.2")) + ` <a href="/x">a</a>` + string(ficheDe(i18n.FR, "203.0.113.3")) + `</p>`
	if s := string(sansFiches([]byte(page))); s != `<p>de 203.0.113.1 à 203.0.113.2 <a href="/x">a</a></p>` {
		t.Errorf("reçu %s", s)
	}
	for _, admin := range []bool{true, false} {
		if s := lienFiche(admin, "203.0.113.4:443"); (s == "/address?ip=203.0.113.4") != admin {
			t.Errorf("admin %v : %q", admin, s)
		}
	}
}

// Trafic web en direct : classement des clients et page Requêtes.
func TestFichesTraficDirect(t *testing.T) {
	for _, admin := range []bool{true, false} {
		x := &lecteurRQ{k: cumulTW{admin: admin}}
		s := &secondeRQ{}
		x.ajouter(s, "web1", &protocole.DirectWeb{Vues: 2, Lignes: []protocole.DirectLigne{{T: 1, Site: "a", Code: 200, Client: "198.51.100.7"}, {T: 2, Site: "a", Code: 200, Client: "192.168.1.9"}}})
		if len(s.Lignes) != 2 || s.Lignes[0].Fiche != admin || s.Lignes[1].Fiche {
			t.Errorf("admin %v : %+v", admin, s.Lignes)
		}
	}
}

// Logs en direct : le lien part avec la ligne, pour un administrateur.
func TestFichesDirect(t *testing.T) {
	for _, admin := range []bool{true, false} {
		q := &req{l: i18n.FR}
		if admin {
			q.u.Role = auth.RoleAdmin
		}
		out := reponseDirect{Lignes: []ligneDirect{{Segs: segmentsDirect("refus de 203.0.113.4 vers 192.168.1.2")}}}
		traduireDirect(q, &out)
		n := 0
		for _, s := range out.Lignes[0].Segs {
			if len(s) == 3 {
				n++
				if s[0] != "203.0.113.4" || s[2] != "/address?ip=203.0.113.4" {
					t.Errorf("morceau %q", s)
				}
			}
		}
		if (n == 1) != admin {
			t.Errorf("admin %v : %d lien(s)", admin, n)
		}
	}
}
