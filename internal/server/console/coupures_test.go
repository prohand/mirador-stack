// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/flotte"
)

// Fiche machine : coupures d'envoi signalées par l'agent, avec leur
// cause (SPEC § 195) ; pas de bloc sans coupure.
func TestCoupuresFicheMachine(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "web1", "web2")
	var id int64
	if err := b.c.db.QueryRow(`SELECT id FROM machines WHERE nom = 'web1'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	m := b.h.maintenant()
	err := flotte.NoterCoupures(context.Background(), b.c.db, id, []protocole.Coupure{{
		Debut: m.Add(-3 * time.Hour).Unix(), Fin: m.Add(-3*time.Hour + 33*time.Minute).Unix(),
		Causes: []string{protocole.CauseDelai, protocole.CausePasserelle}, HTTP: 502, Echecs: 12,
	}}, m)
	if err != nil {
		t.Fatal(err)
	}
	_, corps, _ := b.get(c, "/machines/web1")
	for _, attendu := range []string{`id="coupures" open`, "Coupures d", "envoi</h2>", `title="1 coupure d`, "1 en 30 jours", "33 min",
		"délai dépassé vers le serveur, puis reverse proxy sans réponse de mirador (HTTP 502)", ">12<"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("fiche web1 sans %q", attendu)
		}
	}
	_, corps, _ = b.get(c, "/machines/web2")
	if strings.Contains(corps, `id="coupures"`) {
		t.Error("bloc des coupures sur une machine sans coupure")
	}
}
