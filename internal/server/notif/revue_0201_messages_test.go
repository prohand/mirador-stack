// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Un message trop long était coupé à la dernière ligne vide, même juste après
// le titre : toutes les alertes disparaissaient.
func TestMessageTropLongGardeLesAlertes(t *testing.T) {
	now := time.Date(2027, 1, 2, 8, 0, 0, 0, time.UTC)
	var infos []alertes.Alerte
	for i := range 12 {
		infos = append(infos, alertes.Alerte{ID: int64(i + 1), Regle: "MiseAJourDisponible", Gravite: "info", Resume: fmt.Sprintf("3 mises à jour disponibles sur srv%02d", i),
			Etiquettes: labels.FromStrings("alertname", "MiseAJourDisponible", "instance", fmt.Sprintf("srv%02d", i)), ActiveLe: now.Add(-time.Hour)})
	}
	condense := &Message{Le: now, Gravite: "info", Type: TypeCondense, Systeme: texteCondense(i18n.FR, infos, time.UTC, "https://m.exemple.fr")}
	for _, max := range []int{600, 1024} {
		x := Texte(condense, Mise{Max: max, Langue: i18n.FR})
		if !strings.Contains(x, "srv00") || len(x) > max || len(x) < max/2 {
			t.Errorf("condensé, %d au plus : %d octets\n%s", max, len(x), x)
		}
	}
	// Alerte critique partie par le secours, avec de longues lignes de logs.
	a := alertes.Alerte{ID: 1, Regle: "ServiceEchec", Gravite: "critical", Resume: "nginx en échec sur web1",
		Etiquettes: labels.FromStrings("alertname", "ServiceEchec", "instance", "web1", "name", "nginx.service"), ActiveLe: now.Add(-time.Minute)}
	l := strings.Repeat("x", 150)
	m := &Message{Le: now, Gravite: "critical", Type: TypeAlerte, Actives: []alertes.Alerte{a}, Nouvelles: 1, Secours: "webhook", CanalEnPanne: "telegram",
		Extraits: map[string][]string{cleAlerte(a.Etiquettes): {l, l, l, l, l, l}}}
	b, err := corpsWebhook(FormatPushover, m, Mise{})
	if err != nil || !strings.Contains(string(b), "nginx") {
		t.Errorf("Pushover : l'alerte a disparu (%v)\n%s", err, b)
	}
	if c := chargeDe(m, Mise{}, 1); !strings.Contains(c.Corps, "nginx") {
		t.Errorf("téléphone : l'alerte a disparu\n%s", c.Corps)
	}
	// Une seule ligne trop longue : son début est gardé, coupé entre deux mots.
	long := "Titre\n\n" + strings.Repeat("mot ", 400)
	if x := couperTexte(long, 300, false, false); !strings.Contains(x, "mot mot") || len(x) > 300 || strings.Contains(x, "mo\n") {
		t.Errorf("ligne seule : %q", x)
	}
	if x := couperTexte("<b>Titre</b>\n\n"+strings.Repeat("&lt;é ", 200), 300, true, false); !strings.Contains(x, "&lt;é") || len(x) > 300 {
		t.Errorf("HTML : %q", x)
	}
}
