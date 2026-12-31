// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Incident de plusieurs jours (SPEC § 529) : les heures ont leur jour, et le
// début reste sur la frise même si beaucoup de choses se sont passées depuis.
func TestIncidentLong(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	b.machinesApprouvees(t, "nas", "web")
	debut := m.Add(-12 * 24 * time.Hour)
	r, err := b.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, resume, acquittee_par, acquittee_le) VALUES ('DisquePlein', '{"instance":"nas"}',
		'critical', 'active', ?, ?, '', 'web:admin', ?)`, debut.UnixMilli(), debut.UnixMilli(), debut.Add(48*time.Hour).UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	chgt := func(machine string, le time.Time, quoi string) {
		t.Helper()
		if _, err := b.db.Exec(`INSERT INTO changements(machine, le, type, detail) VALUES (?, ?, 'noyau', ?)`, machine, le.Unix(), quoi); err != nil {
			t.Fatal(err)
		}
	}
	chgt("nas", debut.Add(-10*time.Minute), "la cause → 1")
	for i := range 30 {
		chgt("nas", debut.Add(time.Duration(i+48)*time.Hour), fmt.Sprintf("6.%d → 6.%d", i, i+1))
	}
	// Une autre machine, bavarde : elle ne doit pas cacher le début.
	for i := range 700 {
		chgt("web", debut.Add(time.Duration(i+72*4)*15*time.Minute), "bruit → bruit")
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	lien := "/incidents/" + strconv.FormatInt(id, 10)
	b.post(c, lien, url.Values{"csrf": {b.csrf(c, lien)}, "note": {"disque commandé"}})
	_, corps, _ := b.get(c, lien)
	_, frise, _ := strings.Cut(corps, `class="frise frise-liste"`)
	frise, _, _ = strings.Cut(frise, "</section>")
	loc := fuseau.Load()
	jour := debut.In(loc).Format("02/01 15:04")
	for _, x := range []string{"la cause", "disque commandé", jour, debut.Add(-30*time.Minute).In(loc).Format("02/01 15:04") + " → ", "entre les deux"} {
		if !strings.Contains(frise, x) {
			t.Errorf("frise : %q absent", x)
		}
	}
	if n := strings.Count(frise, `class="ev`); n != friseDebut+friseFin {
		t.Errorf("%d points sur la frise", n)
	}
	_, journal, _ := strings.Cut(corps, `id="incident-journal"`)
	if !strings.Contains(journal, `class="t">`+jour) || strings.Contains(journal, "bruit") || strings.Count(journal, "la cause") != 1 {
		t.Error("liste : jour absent, autre machine ou événement en double")
	}
	if !strings.Contains(corps, "pris en charge par admin le "+debut.Add(48*time.Hour).In(loc).Format("02/01")+" à ") {
		t.Error("prise en charge : jour absent")
	}
}
