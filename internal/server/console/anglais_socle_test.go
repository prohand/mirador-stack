// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"mirador-stack/internal/i18n"
)

// Interface en anglais (SPEC § 159) : menu, vue d'ensemble, Mon compte et
// page de connexion. Le français reste celui d'avant.
func TestAnglaisSocle(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	// Français par défaut : rien ne change.
	if _, c, _ := b.get(cl, "/"); !strings.Contains(c, "Vue d&#39;ensemble") || !strings.Contains(c, "Se déconnecter") {
		t.Fatal("vue d'ensemble : français attendu par défaut")
	}
	_, _, h := b.post(cl, "/account/language", url.Values{"csrf": {b.csrf(cl, "/account")}, "langue": {"en"}, "retour": {"/"}})
	if h.Get("Location") != "/" {
		t.Fatalf("choix de la langue : %q", h.Get("Location"))
	}
	// Vue d'ensemble : titre, menu, boutons.
	_, c, _ := b.get(cl, "/")
	for _, attendu := range []string{`<html lang="en"`, "<title>Overview", "Machines", "Scheduled tasks", "Settings", "Log out", "Monitoring", "Edit the view"} {
		if !strings.Contains(c, attendu) {
			t.Errorf("vue d'ensemble : %q absent", attendu)
		}
	}
	for _, francais := range []string{"Vue d&#39;ensemble", "Se déconnecter", "Réglages", "Tâches planifiées", "Modifier la vue"} {
		if strings.Contains(c, francais) {
			t.Errorf("vue d'ensemble : %q encore en français", francais)
		}
	}
	// Mon compte : titres et boutons.
	_, c, _ = b.get(cl, "/account")
	for _, attendu := range []string{"<title>My account", "Change password", "Recovery codes", "Two-factor authentication", "Interface language"} {
		if !strings.Contains(c, attendu) {
			t.Errorf("Mon compte : %q absent", attendu)
		}
	}
	for _, francais := range []string{"Mon compte", "Changer de mot de passe", "Codes de secours", "Mot de passe actuel"} {
		if strings.Contains(c, francais) {
			t.Errorf("Mon compte : %q encore en français", francais)
		}
	}
	// Page de connexion : navigateur anglais.
	r, _ := http.NewRequest(http.MethodGet, b.srv.URL+"/login", nil)
	r.Header.Set("Accept-Language", "en-US,en;q=0.9")
	resp, err := b.client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	corps, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if s := string(corps); !strings.Contains(s, "Log in") || strings.Contains(s, "Se connecter") || strings.Contains(s, "Mot de passe") {
		t.Error("page de connexion : anglais attendu")
	}
}

// Textes écrits par le code (ruche, portées) : anglais accordé, français
// identique à l'ancien texte.
func TestAnglaisSocleTextes(t *testing.T) {
	n := map[string]int{"cr": 1, "av": 2}
	if got := resumeRucheL(i18n.EN, 1, n); got != "1 item · 1 critical · 2 warnings" {
		t.Errorf("ruche en anglais : %q", got)
	}
	if got, ancien := resumeRucheL(i18n.FR, 3, map[string]int{}), resumeRuche(3, map[string]int{}); got != ancien || got != "3 éléments · tout va bien" {
		t.Errorf("ruche en français : %q", got)
	}
	noms := map[string]string{"machine:2": "web"}
	for p, attendu := range map[string]string{"defaut": "Default", "groupe:lan": "Group lan", "machine:2": "Machine web", "machine:9": "Machine no. 9"} {
		if got := porteeLisibleL(i18n.EN, p, noms); got != attendu {
			t.Errorf("portée %q : %q, attendu %q", p, got, attendu)
		}
	}
}
