// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Revue du 02/01 : chaque essai échouait avant sa correction.

// N° 71 : « element=m » faisait tomber la requête.
func TestEtiquetteElementInconnu(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	jeton := b.csrf(cl, "/items")
	for _, x := range []string{"", "m", "m:", "x:web1"} {
		if code, _, _ := b.post(cl, "/labels", url.Values{"csrf": {jeton}, "element": {x}, "etiquettes": {"a=b"}, "retour": {"/items"}}); code != http.StatusSeeOther {
			t.Errorf("%q : %d", x, code)
		}
	}
	if n := len(b.c.lireEtiquettes(t.Context())); n != 0 {
		t.Errorf("%d étiquettes enregistrées", n)
	}
}

// Un réglage qui ne se lit pas n'est jamais remplacé par les valeurs par défaut.
func TestReglageIllisibleJamaisRemplace(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	cl, secret := b.premierAdmin("admin", mdpAdmin)
	const abime = `{"abîmé`
	csrf := b.csrf(cl, "/items")
	for _, c := range []struct {
		cle, chemin string
		v           url.Values
	}{
		{cleEtiquettes, "/labels", url.Values{"element": {"m:web1"}, "etiquettes": {"a=b"}}},
		{cleObjectifs, "/uptime", url.Values{"cle": {"m:web1"}, "objectif": {"99"}}},
		{cleStatut, "/settings/status-page", url.Values{"action": {"jeton"}}},
		{cleReglageOIDC, "/settings/sso", url.Values{"emetteur": {"https://sso.exemple.fr"}, "client_id": {"x"}, "secret": {"y"}}},
		{cleListesMachines, "/settings/sites", url.Values{"liste": {"sites"}, "action": {"ajouter"}, "valeur": {"Cave"}}},
		{cleParefeu, "/machines/web1", url.Values{"action": {"parefeu"}, "lecture": {"non"}}},
		{cleCouverture, "/backups", url.Values{"action": {"couverture"}, "actif": {"1"}}},
		{"interface", "/settings/interface", url.Values{"action": {"apparence"}, "theme": {"sombre"}, "menu": {"haut"}}},
		{"interface", cheminFonctions, url.Values{"action": {"fonctions"}}},
		{"interface", cheminFonctions, url.Values{"action": {"geoip_pays"}, "pays_carte": {"BE"}}},
		{"interface", "/setup", url.Values{"fuseau": {"Europe/Paris"}}},
	} {
		b.executer(t, `INSERT OR REPLACE INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, 1, 't')`, c.cle, abime)
		c.v.Set("csrf", csrf)
		c.v.Set("code", b.code(secret))
		if code, corps, _ := b.post(cl, c.chemin, c.v); code >= 400 {
			t.Errorf("%s : %d %s", c.chemin, code, corps)
		}
		var s string
		if err := b.db.QueryRow(`SELECT valeur FROM reglages WHERE cle = ?`, c.cle).Scan(&s); err != nil || s != abime {
			t.Errorf("%s, %s : remplacé par %.80s (%v)", c.chemin, c.cle, s, err)
		}
		b.executer(t, `DELETE FROM reglages WHERE cle = ?`, c.cle)
	}
	// « Valeurs par défaut » le remplace : sinon, plus rien ne se règle.
	b.executer(t, `INSERT OR REPLACE INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('interface', ?, 1, 't')`, abime)
	b.post(cl, "/settings/interface", url.Values{"csrf": {csrf}, "action": {"defaut"}})
	if _, _, err := lireInterfaceSur(t.Context(), b.db); err != nil {
		t.Error("« Valeurs par défaut » refusé :", err)
	}
}

// Lecture ratée pendant la relecture régulière : le fuseau et les pages
// affichées restent ceux d'avant.
func TestInterfaceGardeeSiLectureRatee(t *testing.T) {
	aParis(t)
	b := nouveauBanc(t)
	r := interfaceDefaut()
	r.Fuseau, r.Theme = "America/New_York", "sombre"
	if err := b.c.enregistrerInterface(t.Context(), interfaceDefaut(), r, "t", "", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	if err := b.c.ecrireModules(t.Context(), ReglagesModules{Caches: []string{"docker"}}, "t", "", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	annule, fin := context.WithCancel(t.Context())
	fin()
	b.c.appliquerInterface(annule, b.h.maintenant())
	b.c.appliquerModules(annule)
	if x := b.c.interfaceCourante.Load(); fuseau.Load().String() != "America/New_York" || x.Theme != "sombre" || !b.c.modulesCaches()["docker"] {
		t.Errorf("fuseau %s, thème %s", fuseau.Load(), x.Theme)
	}
}

// Objectif de disponibilité affiché tel qu'il est réglé.
func TestObjectifAfficheCommeRegle(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	cl, secret := b.premierAdmin("admin", mdpAdmin)
	b.post(cl, "/uptime", url.Values{"csrf": {b.csrf(cl, "/uptime")}, "cle": {"m:web1"}, "objectif": {"99,999"}, "code": {b.code(secret)}})
	if _, corps, _ := b.get(cl, "/uptime"); !strings.Contains(corps, "99,999") {
		t.Error("objectif de 99,999 pas affiché")
	}
	if _, corps, _ := b.get(cl, "/audit"); !strings.Contains(corps, "99,999") {
		t.Error("audit : objectif de 99,999 pas affiché")
	}
}
