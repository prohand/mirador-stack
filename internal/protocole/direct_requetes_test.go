// SPDX-License-Identifier: GPL-3.0-or-later

package protocole

import (
	"net/url"
	"strings"
	"testing"
)

// Filtre de la page Requêtes (SPEC § 219.16).

func TestLireFiltreDirect(t *testing.T) {
	v := url.Values{"site": {"a.example.org"}, "codes": {"ERR"}, "methode": {"get"}, "chemin": {"/WP"},
		"client": {"203.0.113."}, "logiciel": {"robots"}, "lent": {"800"}, "autre": {"x"}}
	f := LireFiltreDirect(v)
	if f != (FiltreDirect{Site: "a.example.org", Code: "err", Methode: "GET", Chemin: "/WP", Client: "203.0.113.", Logiciel: "robots", LentMs: 800}) {
		t.Fatalf("filtre : %+v", f)
	}
	// Aller-retour par l'en-tête : même filtre, même texte (clés triées).
	g := LireEnteteFiltre(f.Texte())
	if g != f || g.Texte() != f.Texte() || !strings.HasPrefix(f.Texte(), "chemin=") {
		t.Fatalf("en-tête : %+v (%s)", g, f.Texte())
	}
	// Valeurs impossibles : ignorées (filtre plus large).
	for _, x := range []url.Values{{"codes": {"6xx"}}, {"codes": {"42"}}, {"lent": {"-5"}}, {"lent": {"abc"}}, {"codes": {"<b>"}}} {
		if f := LireFiltreDirect(x); !f.Vide() {
			t.Errorf("%v : %+v", x, f)
		}
	}
	if f := LireFiltreDirect(url.Values{"codes": {"404"}}); f.Code != "404" {
		t.Errorf("code exact : %+v", f)
	}
	// Textes bornés, sans caractère de contrôle.
	if f := LireFiltreDirect(url.Values{"site": {"a\nb" + strings.Repeat("x", 300)}}); len(f.Site) > DirectWebTexte || strings.ContainsAny(f.Site, "\n") {
		t.Errorf("site : %q", f.Site)
	}
	// En-tête trop long ou illisible : pas de filtre.
	if f := LireEnteteFiltre("chemin=" + strings.Repeat("a", tailleMaxFiltre)); !f.Vide() {
		t.Error("en-tête trop long accepté")
	}
	if f := LireEnteteFiltre("site=%zz"); !f.Vide() {
		t.Error("en-tête illisible accepté")
	}
	if !LireModeRequetes("web, requetes") || LireModeRequetes("web") || LireModeRequetes("") {
		t.Error("mode requetes")
	}
}

func TestFiltreDirectAccepte(t *testing.T) {
	l := DirectLigne{Site: "a.example.org", Methode: "GET", Chemin: "/wp-login.php", Code: 404, Duree: 0.9,
		Client: "203.0.113.66", Logiciel: "robot zgrab"}
	oui := []FiltreDirect{{}, {Site: "a.example.org"}, {Code: "4xx"}, {Code: "err"}, {Code: "404"}, {Methode: "GET"},
		{Chemin: "WP-LOGIN"}, {Client: "203.0.113.66"}, {Client: "203.0.113."}, {Client: "203.0*"}, {Client: "*"},
		{Logiciel: "robots"}, {Logiciel: "robot zgrab"}, {LentMs: 900}, {Site: "a.example.org", Code: "err", LentMs: 500}}
	for _, f := range oui {
		if !f.Accepte(&l) {
			t.Errorf("refusé : %+v", f)
		}
	}
	non := []FiltreDirect{{Site: "b.example.org"}, {Code: "5xx"}, {Code: "2xx"}, {Code: "403"}, {Methode: "POST"},
		{Chemin: "/api"}, {Client: "203.0.113.6"}, {Client: "198.51."}, {Logiciel: "navigateurs"}, {Logiciel: "outils"},
		{LentMs: 901}}
	for _, f := range non {
		if f.Accepte(&l) {
			t.Errorf("accepté : %+v", f)
		}
	}
	// Durée inconnue : jamais « plus lente que ».
	if (FiltreDirect{LentMs: 1}).Accepte(&DirectLigne{Duree: -1}) {
		t.Error("durée inconnue acceptée")
	}
	// Familles de logiciels.
	for l, f := range map[string]string{"Firefox": "navigateurs", "Chrome mobile": "navigateurs", "curl": "outils",
		"Python requests": "outils", "robot": "robots", "robot Googlebot": "robots"} {
		if !(FiltreDirect{Logiciel: f}).Accepte(&DirectLigne{Logiciel: l}) {
			t.Errorf("%s : pas dans %s", l, f)
		}
	}
	for _, l := range []string{"-", "", "autre"} {
		if (FiltreDirect{Logiciel: "outils"}).Accepte(&DirectLigne{Logiciel: l}) {
			t.Errorf("%q compté comme outil", l)
		}
	}
}

// Relevé de la page Requêtes : 200 lignes permises, 201 refusées ; sans
// le mode, 50 au plus comme avant.
func TestValiderDirectRequetes(t *testing.T) {
	w := &DirectWeb{Requetes: true, Retenues: 500}
	for i := 0; i < DirectRequetesLignes; i++ {
		w.Lignes = append(w.Lignes, DirectLigne{Code: 200, Duree: 0.1})
	}
	if err := w.Valider(); err != nil {
		t.Fatal(err)
	}
	w.Lignes = append(w.Lignes, DirectLigne{})
	if w.Valider() == nil {
		t.Error("201 lignes acceptées")
	}
	w = &DirectWeb{Lignes: make([]DirectLigne, DirectWebLignes+1)}
	if w.Valider() == nil {
		t.Error("51 lignes acceptées sans le mode requetes")
	}
	if (&DirectWeb{Retenues: -1}).Valider() == nil || (&DirectWeb{Filtre: strings.Repeat("a", tailleMaxFiltre+1)}).Valider() == nil {
		t.Error("bornes de retenues ou du filtre")
	}
}
