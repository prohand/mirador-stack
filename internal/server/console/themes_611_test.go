// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"testing"
)

// Les huit thèmes se trouvent depuis le menu, « Aller à… » et Réglages ›
// Interface (SPEC § 611).
func TestThemesFacilesATrouver(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, page, _ := b.get(c, "/")
	pageContient(t, page, []string{`<a class="mc-lien" href="/account#apparence">`}, nil)
	_, page, _ = b.get(c, "/account")
	pageContient(t, page, []string{`id="apparence"`}, nil)
	_, page, _ = b.get(c, "/settings/interface")
	pageContient(t, page, []string{`<a href="/account#apparence">Choisir mon thème</a>`}, nil)
	_, brut, _ := b.get(c, "/data/goto")
	var ds []destination
	if err := json.Unmarshal([]byte(brut), &ds); err != nil {
		t.Fatal(err)
	}
	for _, d := range ds {
		if d.Lien == "/account#apparence" && d.Titre == "Apparence (thème)" && d.Genre == "Page" {
			return
		}
	}
	t.Error("« Aller à… » : pas d'entrée pour les thèmes")
}
