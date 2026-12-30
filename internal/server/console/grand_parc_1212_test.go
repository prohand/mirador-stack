// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"net/url"
	"strings"
	"testing"

	"mirador-stack/internal/server/notif"
)

// Grand parc (12/12) : listes de machines utilisables à 35 machines.
func TestGrandParcListes1212(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant().Unix()
	for i := range 35 {
		if _, err := b.db.Exec(`INSERT INTO machines(nom, statut, type, site, groupe, cree_le, vu_le) VALUES (?, 'approuvee', 'agent', 'lyon', 'web', 1, ?)`,
			fmt.Sprintf("web%02d", i), m); err != nil {
			t.Fatal(err)
		}
	}
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	// Nouvelle règle : sélecteur commun (SPEC § 216), rien du parc dans
	// la page (sites et groupes viennent de la recherche).
	_, corps, _ := b.get(cl, "/rules/new?type=cpu")
	if !strings.Contains(corps, `data-nom="cible" data-raccourcis`) || strings.Contains(corps, "web17") || strings.Contains(corps, `value="site:lyon"`) {
		t.Error("nouvelle règle : pas de sélecteur, ou liste du parc")
	}
	// Sécurité et dépendances : sélecteur commun (recherche serveur, SPEC
	// § 216), aucune liste des 35 machines dans la page.
	for _, page := range []string{"/security", "/mute"} {
		if _, corps, _ = b.get(cl, page); !strings.Contains(corps, "data-choix-machines") || strings.Contains(corps, "web17") {
			t.Errorf("%s : pas de sélecteur, ou liste du parc", page)
		}
	}
}

// Destinataires par site ou groupe (SPEC § 205) : carte de Réglages ›
// Notifications : ajout (code 2FA), liste en clair, refus, retrait.
func TestDestinatairesParSiteConsole(t *testing.T) {
	b := nouveauBanc(t)
	ctx := t.Context()
	if _, err := b.db.Exec(`INSERT INTO machines(nom, statut, type, site, groupe, cree_le, vu_le) VALUES ('web-lyon', 'approuvee', 'agent', 'lyon', 'web', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	r := notif.ReglagesDefaut()
	r.Canaux.Telegram = &notif.Telegram{Actif: true, Jeton: "123456:ABCdefGHIjklMNOpqrSTUvwxYZ0123456789", Chat: "-1001234"}
	if err := notif.EcrireReglages(ctx, b.db, r, cleTest, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	cl, secret := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(cl, "/settings/notifications")
	if !strings.Contains(corps, `id="destinataires"`) || !strings.Contains(corps, `<option value="site:lyon" label="site lyon : 1 machine">`) || !strings.Contains(corps, `<option value="telegram">Telegram</option>`) {
		t.Fatal("carte des destinataires absente ou incomplète")
	}
	b.quitterModeAdmin(cl)
	csrf := b.csrf(cl, "/settings/notifications")
	ajout := url.Values{"csrf": {csrf}, "action": {"destinataire-ajouter"}, "cible": {"site:lyon"}, "canal": {"telegram"}, "adresse": {"-1005555"}, "note": {"équipe de Lyon"}}
	b.post(cl, "/settings/notifications", ajout) // sans code : refusé
	if l, _ := notif.LireReglages(ctx, b.db); len(l.Destinataires) != 0 {
		t.Fatal("destinataire ajouté sans code")
	}
	ajout.Set("code", b.code(secret))
	b.post(cl, "/settings/notifications", ajout)
	l, _ := notif.LireReglages(ctx, b.db)
	if len(l.Destinataires) != 1 || l.Destinataires[0].Adresse != "-1005555" {
		t.Fatalf("destinataire : %+v", l.Destinataires)
	}
	// Le jeton Telegram n'a pas changé (secret gardé à l'écriture).
	if l.Canaux.Telegram == nil || l.Canaux.Telegram.Jeton == r.Canaux.Telegram.Jeton || l.Canaux.Telegram.Jeton == "" {
		t.Error("jeton Telegram perdu ou en clair après l'ajout")
	}
	if _, corps, _ = b.get(cl, "/settings/notifications"); !strings.Contains(corps, "site lyon") || !strings.Contains(corps, "<code>-1005555</code>") {
		t.Error("liste : destinataire absent")
	}
	if !strings.Contains(corps, "→ 1 machine</small>") {
		t.Error("liste : nombre de machines visées absent")
	}
	// Modifier (SPEC § 216) : formulaire prérempli, puis enregistré.
	_, corps, _ = b.get(cl, "/settings/notifications?modifier_dest=0")
	for _, attendu := range []string{"Modifier le destinataire", `name="index" value="0"`, `value="-1005555"`, `value="équipe de Lyon"`,
		`<option value="telegram" selected>`, `value="destinataire-modifier"`, `class="en-modification"`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("modification : %q absent", attendu)
		}
	}
	modif := url.Values{"csrf": {csrf}, "action": {"destinataire-modifier"}, "index": {"0"}, "cible": {"groupe:web"}, "canal": {"telegram"},
		"adresse": {"-1006666"}, "note": {"équipe web"}}
	if _, _, h := b.post(cl, "/settings/notifications", url.Values{"csrf": {csrf}, "action": {"destinataire-modifier"}, "index": {"0"},
		"cible": {"pas une cible"}, "canal": {"telegram"}, "adresse": {"-1006666"}}); h.Get("Location") != "/settings/notifications?modifier_dest=0" {
		t.Errorf("modification refusée : retour vers %q", h.Get("Location"))
	}
	b.post(cl, "/settings/notifications", modif)
	if l, _ := notif.LireReglages(ctx, b.db); len(l.Destinataires) != 1 || l.Destinataires[0] != (notif.Destinataire{Cible: "groupe:web", Canal: "telegram", Adresse: "-1006666", Note: "équipe web"}) {
		t.Errorf("modifié : %+v", l.Destinataires)
	}
	// Refus : ntfy pas réglé, adresse invalide.
	b.post(cl, "/settings/notifications", url.Values{"csrf": {csrf}, "action": {"destinataire-ajouter"}, "cible": {"site:lyon"}, "canal": {"telegram"}, "adresse": {"pas-un-chat"}})
	if l, _ := notif.LireReglages(ctx, b.db); len(l.Destinataires) != 1 {
		t.Error("adresse invalide acceptée")
	}
	// Enregistrer le formulaire principal garde les destinataires.
	b.post(cl, "/settings/notifications", url.Values{"csrf": {csrf}, "action": {"defaut"}})
	if l, _ := notif.LireReglages(ctx, b.db); len(l.Destinataires) != 1 {
		t.Error("« valeurs par défaut » a effacé les destinataires")
	}
	b.post(cl, "/settings/notifications", url.Values{"csrf": {csrf}, "action": {"destinataire-retirer"}, "index": {"0"}})
	if l, _ := notif.LireReglages(ctx, b.db); len(l.Destinataires) != 0 {
		t.Error("retrait")
	}
}
