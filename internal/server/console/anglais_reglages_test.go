// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"strings"
	"testing"
)

// Réglages en anglais (SPEC § 159) : Interface, Sécurité, Journal d'audit,
// Sites et Utilisateurs traduits ; les codes d'action de l'audit restent
// tels quels, leur phrase est traduite.
func TestReglagesEnAnglais(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.post(cl, "/account/language", url.Values{"csrf": {b.csrf(cl, "/account")}, "langue": {"en"}, "retour": {"/settings/interface"}})

	// Un changement d'apparence : message de retour et ligne d'audit.
	_, _, h := b.post(cl, "/settings/interface", url.Values{"csrf": {b.csrf(cl, "/settings/interface")}, "action": {"apparence"},
		"theme": {"sombre"}, "menu": {"gauche"}})
	if h.Get("Location") != "/settings/interface" {
		t.Fatalf("apparence : %q", h.Get("Location"))
	}

	// Le message de retour n'est montré qu'une fois : lu tout de suite
	// (l'ordre de la table ci-dessous change d'un essai à l'autre).
	if _, c, _ := b.get(cl, "/settings/interface"); !strings.Contains(c, ">Interface settings saved<") {
		t.Error("message de retour pas en anglais")
	}

	pages := map[string]struct{ attendus, interdits []string }{
		"/settings/interface": {
			attendus:  []string{"</span>Interface</h1>", "Time zone", "Default appearance", "Français", "English", "Europe/Paris"},
			interdits: []string{"Fuseau horaire", "Apparence par défaut", ">Enregistrer<", "Valeurs par défaut"},
		},
		"/security": {
			attendus:  []string{"Interface security", "2FA required for all accounts", "Lockout after 5 failures", "Restore default values"},
			interdits: []string{"Sécurité de l'interface", "Verrouillage après", ">Enregistrer<"},
		},
		"/audit": {
			attendus:  []string{"</span>Audit log</h1>", "Interface settings changed", "Today · ", "Show automatic actions", "Export to CSV"},
			interdits: []string{"Journal d&#39;audit", "Réglages de l&#39;interface changés", "Aujourd&#39;hui", ">Filtrer<"},
		},
		"/settings/sites": {
			attendus:  []string{"Sites, types and groups", "Machine types", "New site"},
			interdits: []string{"Types de machine", "Nouveau site"},
		},
		"/users": {
			attendus:  []string{"</span>Users</h1>", "active account", "New account", "Change password"},
			interdits: []string{"Utilisateurs</h1>", "Nouveau compte", "Changer le mot de passe"},
		},
	}
	for chemin, p := range pages {
		_, c, _ := b.get(cl, chemin)
		for _, a := range p.attendus {
			if !strings.Contains(c, a) {
				t.Errorf("%s : %q absent", chemin, a)
			}
		}
		for _, f := range p.interdits {
			if strings.Contains(c, f) {
				t.Errorf("%s : français restant %q", chemin, f)
			}
		}
	}

	// Langue des messages : enregistrée avec le formulaire « Général ».
	b.post(cl, "/settings/interface", url.Values{"csrf": {b.csrf(cl, "/settings/interface")}, "action": {"general"},
		"fuseau": {"Europe/Paris"}, "lien": {""}, "ingestion": {""}, "langue_messages": {"en"}})
	if _, c, _ := b.get(cl, "/settings/interface"); !strings.Contains(c, `<option value="en" selected lang="en">`) {
		t.Error("langue des messages non enregistrée")
	}

	// Export CSV : phrase traduite, code d'action inchangé.
	_, c, _ := b.get(cl, "/audit.csv")
	if !strings.Contains(c, "reglages_interface") || !strings.Contains(c, "Interface settings changed") {
		t.Errorf("CSV de l'audit : %q", c)
	}
}
