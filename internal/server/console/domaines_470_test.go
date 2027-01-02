// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/dnspublic"
	"mirador-stack/internal/server/domaines"
)

// Page Domaines et fiche (SPEC § 470) : à faire, lignes à copier, registre,
// sites, notes ; « C'est voulu » retire le point des deux pages.
func TestFicheDomaine(t *testing.T) {
	b, _ := bancMesures(t, "vps1")
	b.executer(t, `UPDATE machines SET derniere_ip = '203.0.113.7' WHERE nom = 'vps1'`)
	b.c.opt.DNSPublic = &dnspublic.Suivi{DB: b.c.db, Journal: b.c.journal}
	b.c.opt.Domaines = &domaines.Suivi{DB: b.c.db}
	m := b.h.maintenant()
	h := m.Add(-time.Hour).Unix()
	b.executer(t, `INSERT INTO domaines(nom, sous, expire, verifie_le, registre) VALUES ('example.org', 'cloud', ?1, ?2, ?3), ('example.com', '', ?1, ?2, '{"etats":["active"]}')`, m.Add(300*unJour).Unix(), h,
		fmt.Sprintf(`{"bureau":"Bureau Deux","etats":["active"],"cree":1262304000,"changements":[{"le":%d,"quoi":%q,"avant":"Bureau Un","apres":"Bureau Deux"}]}`, h, domaines.QuoiBureau))
	b.executer(t, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('dns_public.domaines', '["example.org","mail.example.org"]', 0, 't'), ('dns_public.resultats', ?, 0, 't')`,
		fmt.Sprintf(`{"edition":5,"le":%[1]d,"domaines":{"example.org":{"recoit":true,"spf":{"etat":"attention","texte":"incomplet : finir par « ~all » ou « -all »","detail":"v=spf1 mx"},"dkim":{"etat":"ok","texte":"x"},"dmarc":{"etat":"ok","texte":"x"},
			"hotes":{"example.org":{"adresses":["198.51.100.9"],"vu":1},"cloud.example.org":{"adresses":["203.0.113.7"],"vu":1},"blog.example.org":{"alias":"parti.example","perdu":true,"vu":1}},
			"changements":[{"le":%[1]d,"quoi":"Adresse","avant":"203.0.113.7","apres":"198.51.100.9","hotes":["example.org"]},{"le":%[1]d,"quoi":"Adresse","avant":"198.51.100.1","apres":"203.0.113.7","hotes":["cloud.example.org"]}]},
			"mail.example.org":{"spf":{"etat":"ok","texte":"x"},"dkim":{"etat":"ok","texte":"x"},"dmarc":{"etat":"ok","texte":"x"}}}}`, h))
	c, _ := b.premierAdmin("admin", mdpAdmin)
	page := func(u string) string { t.Helper(); _, x, _ := b.get(c, u); return x }
	liste := page(cheminDomaines)
	pageContient(t, liste, []string{`href="/domains/example.org"><b>example.org</b>`, `href="/domains/example.org"><b>mail.example.org</b>`, "Bureau Deux", "v=spf1 mx ~all", "bureau d'enregistrement changé",
		"Site qui mène à une adresse inconnue", "example.org → " + string(avecFiches("198.51.100.9")), "Sous-domaines qui mènent à un nom disparu", "sans verrou", "Relire maintenant"}, []string{"cloud.example.org → " + string(avecFiches("203.0.113.7")), "Rien à corriger"})
	fiche := page("/domains/example.org")
	pageContient(t, fiche, []string{"</span>example.org</h1>", "01/01/2010", "vps1", "ce nom n'existe plus", `id="mails"`, `id="livraison"`, "mail.example.org", `name="domaine_prix"`}, []string{"example.com"})
	// Sous-domaine : la fiche du domaine ; inconnu : introuvable.
	if code, _, _ := b.get(c, "/domains/mail.example.org"); code != 303 {
		t.Errorf("sous-domaine : %d", code)
	}
	for _, x := range []string{"example.net", "nas.lan", "%3Cscript%3E", ".."} {
		if code, _, _ := b.get(c, "/domains/"+x); code == 200 {
			t.Errorf("%s : ouvert", x)
		}
	}
	// « C'est voulu » : plus dans « À faire ».
	x := page("/cybersecurity?sujet=domaines")
	pageContient(t, x, []string{"Domaine transféré, déverrouillé ou suspendu", "site|example.org|198.51.100.9"}, []string{"site|example.org|203.0.113.7"})
	b.post(c, "/cybersecurity", url.Values{"csrf": {b.csrf(c, cheminDomaines)}, "action": {"accepter"}, "cle": {"site|example.org|198.51.100.9"}, "texte": {"x"}})
	pageContient(t, page(cheminDomaines), nil, []string{"Site qui mène à une adresse inconnue"})

	noter := func(nom string, v url.Values) string {
		t.Helper()
		v.Set("csrf", b.csrf(c, cheminDomaines))
		b.post(c, "/domains/"+nom, v)
		return page("/domains/example.org")
	}
	x = noter("example.org", url.Values{"domaine_prix": {"12,5"}, "domaine_renouvellement": {"auto"}, "domaine_responsable": {"Léa <b>"}, "domaine_note": {"ligne 1\r\nligne 2"}})
	pageContient(t, x, []string{`value="12,50"`, `value="auto" selected`, "Léa &lt;b&gt;", "ligne 1\nligne 2"}, nil)
	pageContient(t, page(cheminDomaines), []string{"12,50 €", "renouvelé tout seul"}, nil)
	for _, v := range []url.Values{{"domaine_prix": {"NaN"}}, {"domaine_prix": {"-3"}}, {"domaine_renouvellement": {"x"}}, {"domaine_responsable": {strings.Repeat("a", 101)}}} {
		if x = noter("example.org", v); !strings.Contains(x, `value="auto" selected`) {
			t.Errorf("%v : accepté", v)
		}
	}
	noter("ailleurs.example", url.Values{"domaine_prix": {"3"}})
	noter("mail.example.org", url.Values{"domaine_prix": {"3"}})
	if m, err := domaines.ListerNotes(t.Context(), b.c.db); err != nil || len(m) != 1 {
		t.Errorf("notes : %v %v", m, err)
	}
	b.post(c, cheminDomaines, url.Values{"csrf": {b.csrf(c, cheminDomaines)}, "action": {"relire"}, "domaine": {"example.org"}})
	if l, err := dnspublic.LireDomaines(t.Context(), b.c.db); err != nil || len(l) != 2 {
		t.Errorf("« Relire maintenant » ne change pas la liste : %v %v", l, err)
	}
	if prixTexte(i18n.EN, 1205) != "12.05" || prixTexte(i18n.FR, 1205) != "12,05" {
		t.Error("prix")
	}
	// Compte en lecture : tout se lit, rien ne s'écrit. Compte limité à un groupe : page fermée.
	lea := b.connecterLecture(t)
	_, x, _ = b.get(lea, "/domains/example.org")
	pageContient(t, x, []string{"12,50 €", "Léa &lt;b&gt;", "Sous-domaines qui mènent à un nom disparu", "Sites et sous-domaines"}, []string{`name="domaine_prix"`, "Relire maintenant", `href="/cybersecurity`})
	for _, v := range []url.Values{{"domaine_prix": {"1"}}, {"action": {"relire"}}} {
		v.Set("csrf", b.csrf(lea, "/domains/example.org"))
		for _, u := range []string{cheminDomaines, "/domains/example.org"} {
			if code, _, _ := b.post(lea, u, v); code != 403 {
				t.Errorf("lecture seule, %s : %d", u, code)
			}
		}
	}
	if m, _ := domaines.ListerNotes(t.Context(), b.c.db); m["example.org"].Prix != 1250 {
		t.Errorf("note changée par un compte en lecture : %+v", m)
	}
	if err := auth.DefinirPerimetre(t.Context(), b.db, "lea", "groupe:web", "test", "", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	b.h.avancer(time.Minute) // le compte est gardé quelques secondes en mémoire
	for _, u := range []string{cheminDomaines, "/domains/example.org"} {
		if code, x, _ := b.get(lea, u); code != 403 || strings.Contains(x, "example.org") {
			t.Errorf("%s ouverte à un compte limité : %d", u, code)
		}
	}
}
