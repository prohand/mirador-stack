// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/flotte"
	essais "mirador-stack/internal/sondes"
)

// Ajouter une sonde à la main (SPEC § 264) : page bâtie comme « Ajouter une
// machine », type choisi par une carte, champs utiles seulement, saisie
// gardée après un refus, fiche de la sonde ensuite.
func TestAjoutSondeALaMain(t *testing.T) {
	b := nouveauBanc(t)
	cl, secret := b.premierAdmin("admin", mdpAdmin)

	// Sans machine avec agent : « Page web » choisie d'office.
	_, corps, _ := b.get(cl, "/probes?ajout=1")
	for _, attendu := range []string{`</span>Ajouter une sonde</h1>`, `class="etapes-ajout"`, "2. Réglages de la page web",
		`<a class="carte lien-carte choisi" aria-current="page" href="/probes?quoi=http#ajouter">`,
		`<input type="hidden" name="type" value="http">`, `data-champs-sonde`, `name="code_http"`, `data-types="http"`,
		"Plus de vérifications", "Options : faite depuis", `<input type="hidden" name="depuis" value="serveur">`, "Ajouter la sonde"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("ajout HTTP : %q absent", attendu)
		}
	}
	if strings.Contains(corps, `name="type" value="tcp"`) || strings.Contains(corps, `class="type-sonde"`) {
		t.Error("type déjà choisi par la carte : pas de boutons de type")
	}
	// Type inconnu : refusé (liste fermée), page web à la place.
	if _, corps, _ = b.get(cl, "/probes?quoi=<x>"); !strings.Contains(corps, `name="type" value="http"`) {
		t.Error("type inconnu : page web attendue")
	}
	_, corps, _ = b.get(cl, "/probes?quoi=tcp")
	if !strings.Contains(corps, "2. Réglages du port TCP") || !strings.Contains(corps, `<input type="hidden" name="type" value="tcp">`) {
		t.Error("carte Port TCP")
	}
	if strings.Contains(corps, "net.ipv4.ping_group_range") {
		t.Error("l'aide sur le ping n'est montrée que pour le ping")
	}

	envoyer := func(v url.Values) (string, string) {
		v.Set("csrf", b.csrf(cl, "/probes?ajout=1"))
		v.Set("action", "ajouter")
		_, c, h := b.post(cl, "/probes", v)
		b.h.avancer(31 * time.Second)
		return c, h.Get("Location")
	}
	// Code 2FA faux : formulaire réaffiché rempli, rien d'enregistré.
	corps, loc := envoyer(url.Values{"code": {"000000"}, "type": {"tcp"}, "nom": {"SSH nas"}, "cible": {"nas.exemple.fr:22"}, "depuis": {"serveur"}})
	if loc != "" || !strings.Contains(corps, `value="nas.exemple.fr:22"`) || !strings.Contains(corps, `value="SSH nas"`) || !strings.Contains(corps, "2. Réglages du port TCP") {
		t.Errorf("code faux : saisie perdue (Location %q)", loc)
	}
	// Refus du contrôle (cible TCP sans port) : saisie gardée aussi.
	corps, loc = envoyer(url.Values{"code": {b.code(secret)}, "type": {"tcp"}, "nom": {"SSH nas"}, "cible": {"nas.exemple.fr"}, "depuis": {"serveur"}})
	if loc != "" || !strings.Contains(corps, `value="nas.exemple.fr"`) || !strings.Contains(corps, "hôte:port attendu") {
		t.Errorf("sonde refusée : formulaire non réaffiché (Location %q)", loc)
	}
	if l, _ := flotte.LireSondes(t.Context(), b.c.db); len(l) != 0 {
		t.Fatalf("rien ne devait être enregistré : %+v", l)
	}
	// Acceptée : fiche de la sonde (premier essai).
	_, loc = envoyer(url.Values{"code": {b.code(secret)}, "type": {"tcp"}, "nom": {"SSH nas"}, "cible": {"nas.exemple.fr:22"}, "depuis": {"serveur"}})
	if loc != "/probes/SSH%20nas" {
		t.Errorf("après ajout : %q", loc)
	}
	l, _ := flotte.LireSondes(t.Context(), b.c.db)
	if len(l) != 1 || l[0].Type != essais.TCP || l[0].Cible != "nas.exemple.fr:22" {
		t.Fatalf("sonde : %+v", l)
	}
}

// Modifier une sonde : même morceau de champs, type en boutons ; une sonde
// HTTP passée en TCP perd son « Ne doit pas contenir » (champ caché, non
// envoyé) au lieu d'être refusée.
func TestModifierSondeChangerType(t *testing.T) {
	b := nouveauBanc(t)
	cl, secret := b.premierAdmin("admin", mdpAdmin)
	if err := flotte.EnregistrerSondes(t.Context(), b.c.db, []essais.Sonde{{Nom: "Site", Type: essais.HTTP, Cible: "https://site.exemple.fr/",
		Depuis: essais.ServeurLocal, ContenuInterdit: "maintenance"}}, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	_, corps, _ := b.get(cl, "/probes/Site")
	for _, attendu := range []string{`class="type-sonde"`, `name="type" value="http" checked`, `name="type" value="tcp"`,
		`value="maintenance"`, `<details class="avance" data-types="http" open>`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("modifier : %q absent", attendu)
		}
	}
	_, _, h := b.post(cl, "/probes", url.Values{"csrf": {b.csrf(cl, "/probes/Site")}, "code": {b.code(secret)}, "action": {"modifier"}, "ancien": {"Site"},
		"nom": {"Site"}, "type": {"tcp"}, "cible": {"site.exemple.fr:443"}, "depuis": {"serveur"}, "machine": {""}})
	l, _ := flotte.LireSondes(t.Context(), b.c.db)
	if len(l) != 1 || l[0].Type != essais.TCP || l[0].ContenuInterdit != "" {
		t.Errorf("passage en TCP (Location %q) : %+v", h.Get("Location"), l)
	}
}
