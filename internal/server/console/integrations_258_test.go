// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Rangement des cartes (SPEC § 258.2) : erreur, à regarder, actives ;
// à configurer et désactivées à part ; ordre du catalogue gardé à rang égal.
func TestRangerCartes(t *testing.T) {
	utiles, proposees := rangerCartes([]carteIntegration{
		{Cle: "a", Etat: "ok"}, {Cle: "b", Etat: "vide"}, {Cle: "c", Etat: "attention"},
		{Cle: "d", Etat: "erreur"}, {Cle: "e", Etat: "ok"}, {Cle: "f", Etat: "eteint"},
	})
	var u, p []string
	for _, k := range utiles {
		u = append(u, k.Cle)
	}
	for _, k := range proposees {
		p = append(p, k.Cle)
	}
	if strings.Join(u, "") != "dcae" || strings.Join(p, "") != "bf" {
		t.Errorf("utiles %v, proposées %v", u, p)
	}
}

// Page (SPEC § 258.2) : tuiles courtes pour les cartes à configurer, comptes
// de chaque famille et de chaque onglet, plus de classe « vide » sur une
// carte (elle mettait tout le texte en italique gris).
func TestPageIntegrationsRangee(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	code, p, _ := b.get(c, "/integrations")
	if code != http.StatusOK {
		t.Fatalf("page : %d", code)
	}
	for _, m := range []string{`class="int-tuile etat-vide"`, `class="int-compte"`, "à ajouter", "Actives (", "À configurer (", `role="search"`} {
		if !strings.Contains(p, m) {
			t.Errorf("« %s » absent", m)
		}
	}
	if strings.Contains(p, `int-carte vide`) || strings.Contains(p, `int-carte etat-vide`) {
		t.Error("une carte à configurer est encore en grande carte")
	}
	// Onglet « À configurer » : rien que des tuiles.
	if _, p, _ := b.get(c, "/integrations?voir=vide"); strings.Contains(p, `class="int-carte `) || !strings.Contains(p, "int-tuile") {
		t.Error("onglet à configurer : grandes cartes ou aucune tuile")
	}
	b.post(c, "/account/language", url.Values{"csrf": {b.csrf(c, "/account")}, "langue": {"en"}, "retour": {"/integrations"}})
	if _, p, _ := b.get(c, "/integrations"); !strings.Contains(p, "to add") || !strings.Contains(p, "To set up (") {
		t.Error("anglais : « to add » absent")
	}
}

// Thèmes (SPEC § 258.1) : chiffres à largeur fixe retirés des noms (tiret
// élargi par Inter), Sobre sans « tnum » sur toute la page, Éditorial à
// onglets soulignés, règles des cartes d'intégration dans chaque apparence.
func TestRetouchesApparences(t *testing.T) {
	brut, err := fs.ReadFile(fichiers, "statique/mirador.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(brut)
	if strings.Contains(css, `td, .pastille, time`) {
		t.Error("les pastilles sont encore en chiffres à largeur fixe")
	}
	if strings.Contains(css, `font-feature-settings: "tnum", "cv11"`) {
		t.Error("Sobre : tnum encore sur toute la page")
	}
	for _, r := range []string{
		`td a, .apercu-puces .pastille, .tuile-machine { font-variant-numeric: normal; }`,
		`:root[data-apparence="editorial"] .onglets a.actif`,
		`:root[data-apparence="editorial"] .int-nom`,
		`:root[data-apparence="sobre"] .int-tete .puce`,
		`:root[data-apparence="ardoise"] .int-tete`,
		`.int-tuile {`,
	} {
		if !strings.Contains(css, r) {
			t.Errorf("règle absente : %s", r)
		}
	}
}
