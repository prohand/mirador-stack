// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"strings"
	"testing"

	"mirador-stack/internal/server/notif"
)

// Heures calmes (revue du 29/11) : visibles dans Réglages › Notifications,
// cochées 22:00 – 07:00 par défaut, modifiables, et une heure fausse refusée.
func TestHeuresCalmesFormulaire(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	ctx := context.Background()
	csrf := b.csrf(c, "/reglages/notifications")
	_, corps, _ := b.get(c, "/reglages/notifications")
	for _, attendu := range []string{`id="heures-calmes"`, `name="calme_debut" value="22:00"`, `name="calme_fin" value="07:00"`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("absent : %s", attendu)
		}
	}
	v := champsFormulaire(t, corps, "data-barre-enregistrer")
	if v.Get("calme_actif") != "1" {
		t.Fatal("heures calmes pas cochées par défaut")
	}
	v.Set("csrf", csrf)
	v.Set("calme_debut", "23:00")
	v.Set("calme_fin", "06:30")
	b.post(c, "/reglages/notifications", v)
	r, _ := notif.LireReglages(ctx, b.db)
	if r.HeuresCalmes == nil || !r.HeuresCalmes.Actif || r.HeuresCalmes.Debut != "23:00" || r.HeuresCalmes.Fin != "06:30" {
		t.Fatalf("non enregistré : %+v", r.HeuresCalmes)
	}
	v.Del("calme_actif")
	b.post(c, "/reglages/notifications", v)
	if r, _ = notif.LireReglages(ctx, b.db); r.HeuresCalmes == nil || r.HeuresCalmes.Actif {
		t.Fatalf("case décochée : %+v", r.HeuresCalmes)
	}
	v.Set("calme_debut", "25:00")
	b.post(c, "/reglages/notifications", v)
	if r, _ = notif.LireReglages(ctx, b.db); r.HeuresCalmes.Debut != "23:00" {
		t.Fatalf("heure fausse enregistrée : %+v", r.HeuresCalmes)
	}
}
