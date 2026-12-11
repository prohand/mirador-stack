// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

// Page d'une alerte (SPEC § 189) : changements de la machine dans les 24 h
// avant le début, avec l'écart ; ni ceux d'une autre machine, ni les plus
// anciens.
func TestChangementsAvantAlerte(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1", "web2")
	m := b.h.maintenant()
	debut := m.Add(-time.Hour)
	for _, x := range [][]any{
		{"web1", debut.Add(-12 * time.Minute).Unix(), "paquets", "openssl 3.0.1 → 3.0.2, curl 8.1 → 8.2, zlib 1.2 → 1.3"},
		{"web1", debut.Add(3 * time.Minute).Unix(), "conteneur", "nginx redémarré"},
		{"web1", debut.Add(-30 * time.Hour).Unix(), "noyau", "trop ancien"},
		{"web2", debut.Add(-5 * time.Minute).Unix(), "noyau", "autre machine"},
	} {
		if _, err := b.c.db.Exec(`INSERT INTO changements(machine, le, type, detail) VALUES (?, ?, ?, ?)`, x...); err != nil {
			t.Fatal(err)
		}
	}
	r, err := b.c.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le) VALUES ('CpuEleve',
		'{"alertname":"CpuEleve","instance":"web1"}', 'warning', 'active', ?, ?)`, debut.UnixMilli(), debut.UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	ida, _ := r.LastInsertId()
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/alerts/"+strconv.FormatInt(ida, 10))
	i := strings.Index(corps, "changements-avant")
	if i < 0 {
		t.Fatal("bloc « Changements avant l'alerte » absent")
	}
	bloc := corps[i:]
	bloc = bloc[:strings.Index(bloc, "</section>")]
	for _, attendu := range []string{"12 min avant", "openssl 3.0.1 → 3.0.2", "juste après", "nginx redémarré", `href="/machines/web1#changements"`} {
		if !strings.Contains(bloc, attendu) {
			t.Errorf("%q absent du bloc : %s", attendu, bloc)
		}
	}
	for _, interdit := range []string{"trop ancien", "autre machine"} {
		if strings.Contains(bloc, interdit) {
			t.Errorf("%q en trop : %s", interdit, bloc)
		}
	}
	// Plus récent d'abord : le conteneur (après le début) avant les paquets.
	if strings.Index(bloc, "juste après") > strings.Index(bloc, "12 min avant") {
		t.Errorf("ordre : %s", bloc)
	}
	// Alerte sans changement : pas de bloc.
	r, _ = b.c.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le) VALUES ('CpuEleve',
		'{"alertname":"CpuEleve","instance":"web2"}', 'warning', 'active', ?, ?)`, m.Add(-48*time.Hour).UnixMilli(), m.Add(-48*time.Hour).UnixMilli())
	idb, _ := r.LastInsertId()
	if _, corps, _ = b.get(c, "/alerts/"+strconv.FormatInt(idb, 10)); strings.Contains(corps, "changements-avant") {
		t.Error("bloc vide affiché")
	}
}
