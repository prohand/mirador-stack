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
	// Nouvelle règle : site et groupe proposés une seule fois.
	_, corps, _ := b.get(cl, "/rules/new")
	if n := strings.Count(corps, `value="site:lyon"`); n != 1 {
		t.Errorf("site:lyon proposé %d fois", n)
	}
	if n := strings.Count(corps, `value="groupe:web"`); n != 1 {
		t.Errorf("groupe:web proposé %d fois", n)
	}
	// Sécurité : champ avec suggestions au lieu d'un menu de 35 machines.
	if _, corps, _ = b.get(cl, "/security"); !strings.Contains(corps, `list="ssh-machines"`) || strings.Contains(corps, `<select name="machine">`) {
		t.Error("adresses SSH : menu au lieu du champ avec suggestions")
	}
	// Dépendances : suggestions pour le parent.
	if _, corps, _ = b.get(cl, "/mute"); !strings.Contains(corps, `list="parents"`) || !strings.Contains(corps, `<datalist id="parents"><option value="web00">`) {
		t.Error("dépendances : pas de suggestions pour le parent")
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
	if !strings.Contains(corps, `id="destinataires"`) || !strings.Contains(corps, `<option value="site:lyon">`) || !strings.Contains(corps, `<option value="telegram">Telegram</option>`) {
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
