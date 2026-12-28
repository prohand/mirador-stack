// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// À quoi ressemble l'alerte (SPEC § 514) : dit quand ça a un sens, dans la
// langue du message.
func TestMessageRessemble(t *testing.T) {
	t0 := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	for l, voulu := range map[i18n.Langue]string{i18n.FR: "Ressemble à : ", i18n.EN: "Looks like: "} {
		for regle, n := range map[string]int{"AttaquesWeb": 1, "ChargeHaute": 0} {
			m := &Message{Le: t0, Type: TypeAlerte, Actives: []alertes.Alerte{alerte(9, regle, alertes.Info, "web1", t0)}}
			if s := Texte(m, Mise{Fuseau: time.UTC, Langue: l}); strings.Count(s, voulu) != n || strings.Count(s, "(T1190)") != n {
				t.Errorf("%v, %s :\n%s", l, regle, s)
			}
		}
	}
}
