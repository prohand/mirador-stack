// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"testing"
	"time"
)

// Adresse confirmée à la main, confirmation finie, mais toujours publiée toute
// seule : son blocage a un début connu, et les alertes en tiennent compte.
func TestBlocageConnuApresFinDeConfirmation(t *testing.T) {
	b := nouveauBanc(t)
	ctx, m := t.Context(), b.h.maintenant()
	r := blocageDefaut()
	r.Actif = true
	r.Ajouts = []AjoutBlocage{{IP: "198.51.100.1", Par: "test", Depuis: m.Add(-8 * unJour).Unix(), Jusqu: m.Add(-unJour).Unix()}}
	if err := b.c.ecrireBlocage(ctx, r, "test", "test", "", m); err != nil {
		t.Fatal(err)
	}
	l := listeCalculee{Publiees: []string{"198.51.100.1"}}
	k := &b.c.blocage
	k.mu.Lock()
	k.suivreAuto(r, listeCalculee{}, m.Add(-2*time.Hour))
	k.suivreAuto(r, l, m.Add(-time.Hour))
	k.liste, k.expire, k.bonne = l, m.Add(time.Hour), true
	k.mu.Unlock()
	if x, oui := b.c.Blocages(ctx, m)("198.51.100.1"); !oui || x.Depuis.Unix() != m.Add(-time.Hour).Unix() {
		t.Errorf("blocage %v depuis %v", oui, x.Depuis)
	}
}
