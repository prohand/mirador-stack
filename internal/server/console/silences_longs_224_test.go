// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/notif"
)

// Silence de plus de 7 jours (SPEC § 224.16) : signalé dans « À regarder »
// et sur la page Silences ; un silence d'une heure ne l'est pas.
func TestSilencesLongs(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	for _, d := range []time.Duration{time.Hour, 30 * 24 * time.Hour} {
		if _, err := notif.AjouterSilence(t.Context(), b.c.db, `{instance="nas"}`, m.Add(-time.Minute), d, "test", "", m); err != nil {
			t.Fatal(err)
		}
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/")
	if !strings.Contains(corps, "1 silence de plus de 7 jours") || !strings.Contains(corps, "le plus long : 30 jours") {
		t.Error("silence long absent de « À regarder »")
	}
	_, corps, _ = b.get(c, "/mute")
	if strings.Count(corps, "long : 30 j") != 1 || strings.Contains(corps, "long : 1 j") {
		t.Error("pastille « long » absente ou en trop sur la page Silences")
	}
}
