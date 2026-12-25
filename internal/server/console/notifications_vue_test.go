// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/notif"
)

// Ordre des canaux (SPEC § 262) : réglés d'abord, Olvid caché si son module
// l'est et qu'il n'est pas actif.
func TestCanauxVueOrdre(t *testing.T) {
	cn := notif.Canaux{Ntfy: &notif.Ntfy{Actif: true}, Telegram: &notif.Telegram{}}
	l, regles, ajout := canauxVue(cn, true)
	if len(l) != 6 || l[0].Nom != notif.NomNtfy || regles != 1 || ajout != 4 {
		t.Fatalf("ordre : %+v (%d réglés, %d à ajouter)", l, regles, ajout)
	}
	if o := l[len(l)-1]; o.Nom != notif.NomOlvid || !o.Cache {
		t.Errorf("Olvid : %+v", o)
	}
	cn.Olvid = &notif.Olvid{Actif: true}
	if l, _, _ = canauxVue(cn, true); l[1].Nom != notif.NomOlvid || l[1].Cache {
		t.Errorf("Olvid actif : toujours montré, %+v", l[1])
	}
}

// Bloc « Avancé » : ouvert seul dès qu'un de ses réglages n'est plus le défaut.
func TestRoutageAvanceModifie(t *testing.T) {
	d := notif.ReglagesDefaut()
	if routageAvanceModifie(d, d) {
		t.Fatal("défaut : rien de modifié")
	}
	r := notif.ReglagesDefaut()
	ro := r.Routes[alertes.Avertissement]
	ro.Escalade = alertes.Duree(time.Hour)
	r.Routes[alertes.Avertissement] = ro
	if !routageAvanceModifie(r, d) {
		t.Error("escalade changée : non vue")
	}
	r = notif.ReglagesDefaut()
	r.GrouperPar = []string{"alertname"}
	if !routageAvanceModifie(r, d) {
		t.Error("étiquettes changées : non vues")
	}
	if !testReussi([]testCanal{{Fait: 1, Statut: "echec"}, {Fait: 2, Statut: "ok"}}) || testReussi([]testCanal{{Statut: "ok"}}) {
		t.Error("test réussi mal compté")
	}
}

// Page simplifiée (SPEC § 262) : principal et secours dans « État » (même
// formulaire que le reste), guide, cartes « Ajouter un canal », heartbeat
// à part, résumé de la semaine enregistré par le bouton commun, mode par
// un bouton du formulaire.
func TestPageNotificationsSimplifiee(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	ctx := context.Background()
	_, corps, _ := b.get(c, "/settings/notifications")
	form := strings.Index(corps, `id="form-notif"`)
	for _, attendu := range []string{`<select name="principal"`, `<select name="secours"`, `class="notif-guide"`, `value="mode:actif"`,
		"Aucun canal réglé : rien ne peut partir.", `<h3 class="ajout-titre">Ajouter un canal</h3>`, `class="canal inactif carte-ajout" id="canal-telegram"`,
		`id="routage-avance"`, `id="canal-heartbeat"`, `name="resume_heure"`, `id="bascule"`, `data-actif-canal`} {
		i := strings.Index(corps, attendu)
		if i < 0 {
			t.Errorf("absent : %s", attendu)
		} else if i < form {
			t.Errorf("hors du formulaire commun : %s", attendu)
		}
	}
	for _, absent := range []string{`value="inverser"`, `class="carte lien-modeles"`, "Principal, secours, bascule", `name="action" value="resume"`, `id="routage-avance" data-memoire-ouvert="notif-avance" data-ouvrir`} {
		if strings.Contains(corps, absent) {
			t.Errorf("encore là : %s", absent)
		}
	}
	// Tout le formulaire renvoyé : résumé de la semaine changé, escalade changée.
	csrf := b.csrf(c, "/settings/notifications")
	v := champsFormulaire(t, corps, "data-barre-enregistrer")
	v.Set("csrf", csrf)
	v.Set("resume_jour", "3")
	v.Set("resume_heure", "18:30")
	v.Set("escalade_warning", "1h")
	v.Set("ntfy_url", "https://ntfy.exemple.fr/sujet")
	v.Set("principal", "ntfy")
	if _, _, ent := b.post(c, "/settings/notifications", v); ent.Get("Location") != "/settings/notifications" {
		t.Fatalf("retour : %q", ent.Get("Location"))
	}
	if r := b.c.lireResume(ctx); r.Jour != 3 || r.Heure != "18:30" || !r.Actif {
		t.Errorf("résumé non enregistré par le bouton commun : %+v", r)
	}
	_, corps, _ = b.get(c, "/settings/notifications")
	if !strings.Contains(corps, `id="routage-avance" data-memoire-ouvert="notif-avance" data-ouvrir`) {
		t.Error("escalade changée : bloc « Avancé » pas ouvert d'office")
	}
	// Saisie dans une carte « Ajouter » sans cocher « Actif » (sans JavaScript) :
	// gardée, le canal reste une carte à ajouter.
	if !strings.Contains(corps, `class="canal inactif carte-ajout" id="canal-ntfy"`) || !strings.Contains(corps, `value="https://ntfy.exemple.fr/sujet"`) {
		t.Error("ntfy décrit mais inactif : carte ou adresse perdue")
	}
	v.Set("ntfy_actif", "1")
	b.post(c, "/settings/notifications", v)
	_, corps, _ = b.get(c, "/settings/notifications")
	if i, j := strings.Index(corps, `id="canal-ntfy"`), strings.Index(corps, "<summary>Ajouter un canal</summary>"); i < 0 || j < 0 || i > j {
		t.Error("ntfy actif : pas en tête, avant « Ajouter un canal »")
	}
	// Heure du résumé invalide : rien n'est enregistré.
	v.Set("resume_heure", "25:00")
	v.Set("escalade_warning", "0s")
	b.post(c, "/settings/notifications", v)
	if r, _ := notif.LireReglages(ctx, b.db); r.Routes[alertes.Avertissement].Escalade != alertes.Duree(time.Hour) {
		t.Error("heure du résumé invalide : le reste enregistré quand même")
	}
	// « Activer l'envoi » : bouton du formulaire, seul le mode change ; le guide part.
	b.post(c, "/settings/notifications", url.Values{"csrf": {csrf}, "action": {"mode:actif"}, "principal": {"telegram"}})
	r, _ := notif.LireReglages(ctx, b.db)
	if r.Mode != notif.Actif || r.Canaux.Principal != "ntfy" {
		t.Errorf("mode:actif : mode %s, principal %s", r.Mode, r.Canaux.Principal)
	}
	_, corps, _ = b.get(c, "/settings/notifications")
	if strings.Contains(corps, `class="notif-guide"`) || !strings.Contains(corps, `value="mode:ombre"`) {
		t.Error("envoi actif : guide encore là ou bouton « Passer en ombre » absent")
	}
}
