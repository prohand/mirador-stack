// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Intégrations simplifiées (SPEC § 271) : plus de cases en haut, propositions
// repliées par famille (ouvertes avec « À configurer » ou une recherche),
// « Cacher » en × dans la tête des cartes.
func TestPageIntegrationsSimple(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, p, _ := b.get(c, "/integrations")
	for _, absent := range []string{`class="kpis kpis-integ"`, `<p class="sous">Tout ce que mirador relève`, `class="int-cacher" title=`} {
		if strings.Contains(p, absent) {
			t.Errorf("%q encore présent", absent)
		}
	}
	for _, attendu := range []string{`<h1 title="Tout ce que mirador relève`, `<details class="int-a-ajouter"><summary><b>+ `} {
		if !strings.Contains(p, attendu) {
			t.Errorf("%q absent", attendu)
		}
	}
	if strings.Contains(p, `class="int-carte `) && !strings.Contains(p, `<form method="post" action="/integrations" class="int-cacher-x">`) {
		t.Error("carte sans le × « Cacher »")
	}
	// Onglet « À configurer » et recherche : propositions ouvertes d'office.
	for _, u := range []string{"/integrations?voir=vide", "/integrations?q=telegram"} {
		if _, p, _ := b.get(c, u); !strings.Contains(p, `<details class="int-a-ajouter" open data-ouvert>`) {
			t.Errorf("%s : propositions pas ouvertes", u)
		}
	}
}

// « Prévenu par N règles ▾ » (SPEC § 271) : le nombre compte aussi les
// règles « et N autres », la liste reste dans le bloc replié.
func TestGabaritPrevenuPar(t *testing.T) {
	b := nouveauBanc(t)
	d := donneesIntegrations{Familles: []familleIntegration{{Titre: "Réseau", Ancre: "reseau", Cartes: []carteIntegration{{
		Cle: "snmp", Nom: "SNMP", Etat: "ok", Lien: "/snmp",
		Alerte: alerteCarte{Actives: []regleLiee{{Nom: "LienLent", Libelle: "Lien plus lent", Lien: "/rules/LienLent", Active: true}}, NbPlus: 2},
	}}}}}
	w := httptest.NewRecorder()
	b.c.pages.executer(w, http.StatusOK, "integrations", Page{CSRF: "jeton", Admin: true, D: d})
	p := w.Body.String()
	for _, attendu := range []string{`<details class="int-regles"><summary>Prévenu par 3 règles</summary><a href="/rules/LienLent"`, "et 2 autres"} {
		if !strings.Contains(p, attendu) {
			t.Errorf("%q absent", attendu)
		}
	}
}
