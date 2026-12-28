// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/notif"
)

// Le même fichier importé deux fois ne double rien (SPEC § 468).
func TestImportSansDoublon(t *testing.T) {
	b := nouveauBanc(t)
	ctx, m := t.Context(), b.h.maintenant()
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	rec := &notif.Recurrence{Jours: []string{"dim"}, Heure: "03:00", Duree: alertes.Duree(time.Hour), Fuseau: "Europe/Paris"}
	_, e1 := notif.AjouterMaintenance(ctx, b.db, "machine:nas", m, m.Add(2*time.Hour), nil, "test", "disque", m)
	_, e2 := notif.AjouterMaintenance(ctx, b.db, "machine:nas", time.Time{}, time.Time{}, rec, "test", "", m)
	_, e3 := notif.AjouterInhibition(ctx, b.db, `{alertname="A"}`, `{alertname="B"}`, []string{"instance"}, "test", "", m)
	_, e4 := notif.AjouterDependance(ctx, b.db, "machine:nas", "routeur", "test", "", m)
	for _, err := range []error{e1, e2, e3, e4} {
		if err != nil {
			t.Fatal(err)
		}
	}
	_, yaml, _ := b.get(cl, "/settings/export.yaml")
	compter := func() (n int) {
		for _, table := range []string{"maintenances", "inhibitions", "dependances"} {
			var x int
			if err := b.db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&x); err != nil {
				t.Fatal(err)
			}
			n += x
		}
		return n
	}
	champs := url.Values{"csrf": {b.csrf(cl, "/settings/export")}, "parties": {"sourdine"}}
	if _, page := b.postFichier(cl, "/settings/import", champs, yaml); compter() != 4 || strings.Count(page, "déjà là") != 4 {
		t.Errorf("%d éléments au lieu de 4\n%s", compter(), page)
	}
	// Tout effacé : l'import remet tout, et une seule fois.
	if _, err := b.db.Exec(`DELETE FROM maintenances; DELETE FROM inhibitions; DELETE FROM dependances`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		b.postFichier(cl, "/settings/import", champs, yaml)
		if compter() != 4 {
			t.Errorf("%d éléments au lieu de 4", compter())
		}
	}
}
