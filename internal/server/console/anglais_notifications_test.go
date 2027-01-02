// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"mirador-stack/internal/server/notif"
)

// Traduction (SPEC § 159) : pages Notifications et Modèles des messages en
// anglais (langue du compte), aperçus et page de statut publique dans la
// langue des messages (Réglages › Interface).
func TestAnglaisNotifications(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.post(cl, "/account/language", url.Values{"csrf": {b.csrf(cl, "/account")}, "langue": {"en"}})

	_, page, _ := b.get(cl, "/settings/notifications")
	for _, attendu := range []string{"</span>Notifications</h1>", "Primary channel", "Backup channel", "When to notify",
		"Weekly summary", "To get started", "Add a channel", "Restore default values", `every <select name="resume_jour"`, `<option value="1" selected>Monday</option>`} {
		if !strings.Contains(page, attendu) {
			t.Errorf("Notifications : %q absent", attendu)
		}
	}
	for _, francais := range []string{"Canal principal", "Quand prévenir", "Résumé de la semaine", "Enregistrer</button>"} {
		if strings.Contains(page, francais) {
			t.Errorf("Notifications : %q (français) encore là", francais)
		}
	}

	// Modèles des messages : interface en anglais ; aperçu et point de
	// départ dans la langue des messages (français par défaut, puis anglais).
	_, page, _ = b.get(cl, "/settings/notifications/templates")
	for _, attendu := range []string{"</span>Message templates</h1>", "Template \"Alert\"", "Preview (sample alerts)", "depuis"} {
		if !strings.Contains(page, attendu) {
			t.Errorf("Modèles : %q absent", attendu)
		}
	}
	r, err := notif.LireReglages(ctx, b.c.db)
	if err != nil {
		t.Fatal(err)
	}
	r.Langue = "en"
	if err := notif.EcrireReglages(ctx, b.c.db, r, b.c.opt.Cle, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	_, page, _ = b.get(cl, "/settings/notifications/templates")
	for _, attendu := range []string{"Mirador: {{.Nb}} alert(s)", "since ", "/volume1: 96% used"} {
		if !strings.Contains(page, attendu) {
			t.Errorf("Modèles (messages en anglais) : %q absent", attendu)
		}
	}

	// Page de statut : langue des messages lue dans Réglages › Interface.
	ri := interfaceDefaut()
	ri.LangueMessages = "en"
	bi, _ := json.Marshal(ri)
	bs, _ := json.Marshal(ReglagesStatut{Actif: true, Titre: titreStatutDefaut, Jeton: "jeton-de-test-assez-long-123"})
	for cle, v := range map[string][]byte{"interface": bi, cleStatut: bs} {
		if _, err := b.c.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, 0, 'test')
			ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur`, cle, string(v)); err != nil {
			t.Fatal(err)
		}
	}
	code, page, _ := b.get(b.client(), "/status/jeton-de-test-assez-long-123")
	if code != http.StatusOK {
		t.Fatalf("page de statut : %d", code)
	}
	for _, attendu := range []string{`<html lang="en"`, "<title>Service status</title>", "No services to show yet.",
		"No incidents in the last 14 days.", "Updated "} {
		if !strings.Contains(page, attendu) {
			t.Errorf("statut : %q absent", attendu)
		}
	}
	if strings.Contains(page, "Mis à jour") || strings.Contains(page, "État des services") {
		t.Error("statut : français encore là")
	}
}
