// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/notif"
)

// TestSanteBattement : le battement vers HetrixTools est dit sur la page
// Santé (ligne Notifications), et la ligne des sondes du serveur précise
// qu'il n'en est pas une (retour du 08/12).
func TestSanteBattement(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	ctx := context.Background()
	if hb := b.c.battement(ctx); hb != "" {
		t.Fatalf("battement arrêté : %q", hb)
	}
	r, err := notif.LireReglages(ctx, b.c.db)
	if err != nil {
		t.Fatal(err)
	}
	r.Canaux.Heartbeat = &notif.Heartbeat{Actif: true, Service: "hetrixtools", URL: "https://sm.example.net/hb/essai", Intervalle: alertes.Duree(time.Minute)}
	if err := notif.EcrireReglages(ctx, b.c.db, r, b.c.opt.Cle, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	if hb := b.c.battement(ctx); hb != "HetrixTools" {
		t.Fatalf("battement : %q", hb)
	}
	// Le nom suit le service choisi.
	r.Canaux.Heartbeat.Service = "healthchecks"
	if err := notif.EcrireReglages(ctx, b.c.db, r, b.c.opt.Cle, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	if hb := b.c.battement(ctx); hb != "Healthchecks.io" {
		t.Errorf("Healthchecks : %q", hb)
	}
	// Service « autre » : le nom du site, jamais le chemin (secret).
	r.Canaux.Heartbeat.Service, r.Canaux.Heartbeat.URL = "", "https://kuma.example.org/api/push/jeton-secret"
	if err := notif.EcrireReglages(ctx, b.c.db, r, b.c.opt.Cle, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	if hb := b.c.battement(ctx); hb != "kuma.example.org" {
		t.Errorf("autre : %q", hb)
	}
	r.Canaux.Heartbeat.Service, r.Canaux.Heartbeat.URL = "hetrixtools", "https://sm.example.net/hb/essai"
	if err := notif.EcrireReglages(ctx, b.c.db, r, b.c.opt.Cle, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	_, corps, _ := b.get(c, "/mirador-health")
	// Texte de la page : apostrophe échappée par html/template.
	if strings.Contains(corps, "jeton-secret") {
		t.Error("chemin secret affiché")
	}
	if !strings.Contains(corps, "le heartbeat vers HetrixTools n&#39;est pas une sonde") {
		i := strings.Index(corps, "Sondes du serveur")
		t.Errorf("ligne des sondes du serveur : heartbeat non expliqué : %.400s", corps[max(i, 0):])
	}

}
