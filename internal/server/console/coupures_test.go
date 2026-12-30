// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/alertes"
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
		"délai dépassé vers le serveur, puis reverse proxy sans réponse de Mirador (HTTP 502)", ">12<"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("fiche web1 sans %q", attendu)
		}
	}
	_, corps, _ = b.get(c, "/machines/web2")
	if strings.Contains(corps, `id="coupures"`) {
		t.Error("bloc des coupures sur une machine sans coupure")
	}
}

// Coupures de courant (SPEC § 436) : deux alertes qui se suivent sur le même
// onduleur n'en font qu'une ; machines muettes du site rapprochées.
func TestTrouverCourant(t *testing.T) {
	t0 := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	a := func(regle, machine string, debut, fin int) alertes.Alerte {
		x := alertes.Alerte{Regle: regle, Etiquettes: labels.FromStrings("instance", machine), ActiveLe: t0.Add(time.Duration(debut) * time.Minute)}
		if fin > 0 {
			x.Fin = t0.Add(time.Duration(fin) * time.Minute)
		}
		return x
	}
	sites := map[string]string{"nas": "maison", "pve": "maison", "dns": "maison", "vps": "ovh", "seul": ""}
	l := trouverCourant([]alertes.Alerte{a("OB", "nas", 9, 40), a("OB", "nas", 0, 10), a("Muet", "pve", 12, 50), a("Muet", "dns", -60, -50),
		a("Muet", "vps", 5, 9), a("OB", "seul", 100, 0), a("OB", "supprimee", 1, 2)}, []string{"OB"}, []string{"Muet"}, sites)
	if len(l) != 2 || l[0].Site != sansSite || !l[0].Fin.IsZero() || l[1].Duree(t0) != 40*time.Minute || strings.Join(l[1].Muettes, ",") != "pve" {
		t.Errorf("coupures : %+v", l)
	}
}
