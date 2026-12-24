// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mirador-stack/internal/server/geoip"
)

// La page dit pourquoi les hébergeurs manquent (SPEC § 327).
func TestEtatReseauxBlocage(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	refus := httptest.NewServer(http.NotFoundHandler())
	defer refus.Close()
	b.c.opt.Reseaux = &geoip.Base{Dossier: t.TempDir(), Journal: slog.New(slog.DiscardHandler), Adresse: refus.URL + "/%s", Reseaux: true}
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	page := func() string {
		_, corps, _ := b.get(cl, "/blocked-flows?vue=blocage")
		return corps
	}
	if s := page(); strings.Contains(s, "Hébergeurs") {
		t.Error("liste coupée : rien à dire")
	}
	r := blocageDefaut()
	r.Actif = true
	if err := b.c.ecrireBlocage(ctx, r, "test", "test", "", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	if s := page(); !strings.Contains(s, "base en cours de téléchargement") {
		t.Error("attente non dite")
	}
	b.c.demanderGeoIP()
	b.c.opt.Reseaux.Tour(ctx, b.h.maintenant(), true)
	if s := page(); !strings.Contains(s, "Hébergeurs : téléchargement impossible") || !strings.Contains(s, "404") {
		t.Error("échec non dit")
	}
	avant := lireInterface(ctx, b.db)
	apres := avant
	apres.GeoIP = false
	if err := b.c.enregistrerInterface(ctx, avant, apres, "test", "", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	if s := page(); !strings.Contains(s, "est désactivé") {
		t.Error("réglage coupé non dit")
	}
}
