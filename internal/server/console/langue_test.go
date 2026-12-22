// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Langue (demande du 08/12, SPEC § 159) : choisie dans Mon compte, gardée
// pour la page de connexion ; navigateur anglais → anglais par défaut.
func TestLangueDuCompte(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	if _, c, _ := b.get(cl, "/settings/ipam"); !strings.Contains(c, `<html lang="fr"`) || !strings.Contains(c, "Aucune adresse n'est relevée tant que l'IPAM") {
		t.Fatal("français par défaut attendu")
	}
	_, _, h := b.post(cl, "/account/language", url.Values{"csrf": {b.csrf(cl, "/account")}, "langue": {"en"}, "retour": {"/settings/ipam"}})
	if h.Get("Location") != "/settings/ipam" || !strings.Contains(h.Get("Set-Cookie"), "mirador_langue=en") {
		t.Fatalf("choix de la langue : %q %q", h.Get("Location"), h.Get("Set-Cookie"))
	}
	_, c, _ := b.get(cl, "/settings/ipam")
	for _, attendu := range []string{`<html lang="en"`, "No address is collected until IPAM", "days (1 to 365)", `<option value="en" selected`} {
		if attendu == `<option value="en" selected` {
			_, c2, _ := b.get(cl, "/account")
			if !strings.Contains(c2, attendu) {
				t.Errorf("Mon compte : %q absent", attendu)
			}
			continue
		}
		if !strings.Contains(c, attendu) {
			t.Errorf("anglais : %q absent", attendu)
		}
	}
	if code, _, _ := b.post(cl, "/account/language", url.Values{"csrf": {b.csrf(cl, "/account")}, "langue": {"de"}}); code != http.StatusBadRequest {
		t.Errorf("langue inconnue : %d", code)
	}
	// Page de connexion : navigateur anglais → anglais ; lien « Français »
	// gardé dans le cookie.
	nav := b.client()
	r, _ := http.NewRequest(http.MethodGet, b.srv.URL+"/login", nil)
	r.Header.Set("Accept-Language", "en-GB,en;q=0.9")
	resp, err := nav.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	corps, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(corps), `<html lang="en"`) {
		t.Error("navigateur anglais : page de connexion pas en anglais")
	}
	if code, _, h := b.get(nav, "/login?lang=fr"); code != http.StatusSeeOther || h.Get("Location") != "/login" {
		t.Errorf("lien Français : %d", code)
	}
	if _, c, _ := b.get(nav, "/login"); !strings.Contains(c, `<html lang="fr"`) {
		t.Error("cookie de langue non suivi")
	}
}
