// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/dnspublic"
	"mirador-stack/internal/server/domaines"
)

// Points regroupés (SPEC § 534) : un volet par domaine principal, un même genre
// de point dit une fois, les lignes DNS restent séparées.
func TestGrouperAFaire(t *testing.T) {
	ligne := []dnspublic.Ligne{{Nom: "a", Type: "TXT", Valeur: "v"}}
	g := grouperAFaire(i18n.FR, []aFaireDomaine{
		{Gravite: "erreur", Domaine: "b.fr", Titre: "T", Texte: "un", Cle: "1"},
		{Gravite: "erreur", Domaine: "b.fr", Titre: "T", Texte: "deux", Cle: "2"},
		{Gravite: "erreur", Domaine: "a.fr", Titre: "SPF", Cle: "3", Lignes: ligne},
		{Gravite: "erreur", Domaine: "a.fr", Titre: "SPF", Cle: "4", Lignes: ligne},
		{Gravite: "attention", Domaine: "www.b.fr", Titre: "T", Texte: "trois"},
	})
	if len(g) != 2 || g[0].Domaine != "b.fr" || !g[0].Ouvert || g[1].Ouvert || len(g[1].Points) != 2 {
		t.Fatalf("%+v", g)
	}
	p := g[0].Points
	if len(p) != 2 || strings.Join(p[0].Cles, ",") != "1,2" || strings.Join(p[0].Textes, ",") != "un,deux" || p[1].Domaine != "www.b.fr" || g[0].Resume != "T" {
		t.Errorf("%+v", g[0])
	}
}

// Frise : douze mois, un domaine déjà fini au premier, plus d'un an à part.
func TestFinsParMois(t *testing.T) {
	m := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	d := func(nom string, j int) domaines.Domaine {
		return domaines.Domaine{Nom: nom, Expire: m.AddDate(0, 0, j)}
	}
	f := finsParMois(i18n.FR, []domaines.Domaine{d("tard.example", 500), d("janvier.example", 20), d("fini.example", -90), {Nom: "sans.example"}, d("novembre.example", 330)},
		map[string]domaines.Note{"janvier.example": {Renouvellement: domaines.RenouvelleAuto}}, m)
	if len(f.Mois) != 12 || f.Vide || f.Mois[0].Annee != 2026 || f.Mois[1].Annee != 2027 || f.Mois[2].Annee != 0 || f.Mois[1].Nom != "janvier" {
		t.Fatalf("%+v", f)
	}
	if l := f.Mois[0].Lignes; len(l) != 1 || l[0].Classe != "erreur" {
		t.Errorf("déjà fini : %+v", l)
	}
	if l := f.Mois[1].Lignes; len(l) != 1 || !l[0].Auto || l[0].Jour != "18/01" {
		t.Errorf("janvier : %+v", l)
	}
	if len(f.Mois[11].Lignes) != 1 || len(f.Apres) != 1 || len(f.SansDate) != 1 {
		t.Errorf("%+v", f)
	}
	if f := finsParMois(i18n.FR, []domaines.Domaine{{Nom: "sans.example"}}, nil, m); !f.Vide {
		t.Error("vide attendu")
	}
}

// Plusieurs points acceptés en un clic ; trop, ou un vide : rien n'est écrit.
func TestAccepterPlusieursPoints(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	poster := func(action string, cles ...string) int {
		t.Helper()
		b.post(c, "/cybersecurity", url.Values{"csrf": {b.csrf(c, "/cybersecurity")}, "action": {action}, "cle": cles, "texte": {"x"}, "retour": {"domaines"}})
		var l []pointAccepte
		if _, err := lireJSONReglage(t.Context(), b.c.db, cleCyberAcceptes, &l); err != nil {
			t.Fatal(err)
		}
		return len(l)
	}
	if n := poster("accepter", "a", "b", "b"); n != 2 {
		t.Errorf("deux points : %d", n)
	}
	for _, cles := range [][]string{{"c", ""}, {}, {strings.Repeat("a", 201)}} {
		if n := poster("accepter", cles...); n != 2 {
			t.Errorf("%d clés : %d points", len(cles), n)
		}
	}
	var trop []string
	for i := range maxClesCyber + 1 {
		trop = append(trop, "t"+strings.Repeat("x", i))
	}
	if n := poster("reporter", trop...); n != 2 {
		t.Errorf("trop de clés : %d", n)
	}
	if n := poster("remettre", "a"); n != 1 {
		t.Errorf("remis : %d", n)
	}
}

// Blocs à jour tout seuls : présents même vides ; la note, elle, ne bouge pas.
func TestDomainesVivants(t *testing.T) {
	b, _ := bancMesures(t)
	b.c.opt.DNSPublic = &dnspublic.Suivi{DB: b.c.db, Journal: b.c.journal}
	m := b.h.maintenant()
	b.executer(t, `INSERT INTO domaines(nom, sous, expire, verifie_le, registre) VALUES ('example.org', '', ?1, ?2, '{}')`, m.Add(20*unJour).Unix(), m.Unix())
	c, _ := b.premierAdmin("admin", mdpAdmin)
	for u, ids := range map[string][]string{
		cheminDomaines:         {"dom-bilan", "dom-afaire", "dom-fins", "dom-liste", "dom-changements", "dom-certificats"},
		"/domains/example.org": {"dom-afaire", "dom-registre", "dom-sites", "dom-protections", "dom-changements", "dom-certificats"},
	} {
		_, x, _ := b.get(c, u)
		for _, id := range ids {
			if !strings.Contains(x, `<div class="vivant" id="`+id+`" data-vivant="domaines`) {
				t.Errorf("%s : pas de bloc %s", u, id)
			}
		}
	}
	_, x, _ := b.get(c, "/domains/example.org")
	pageContient(t, x, []string{`<details class="dom-ecrire" id="ecrire-note">`, "Écrire une note"}, nil)
	_, x, _ = b.get(c, cheminDomaines)
	pageContient(t, x, []string{"Prochaine fin de domaine", "example.org", `id="fins"`}, []string{"Prix par an"})
}
