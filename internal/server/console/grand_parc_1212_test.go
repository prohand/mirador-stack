// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"strings"
	"testing"
)

// Grand parc (12/12) : listes de machines utilisables à 35 machines.
func TestGrandParcListes1212(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant().Unix()
	for i := range 35 {
		if _, err := b.db.Exec(`INSERT INTO machines(nom, statut, type, site, groupe, cree_le, vu_le) VALUES (?, 'approuvee', 'agent', 'lyon', 'web', 1, ?)`,
			fmt.Sprintf("web%02d", i), m); err != nil {
			t.Fatal(err)
		}
	}
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	// Nouvelle règle : site et groupe proposés une seule fois.
	_, corps, _ := b.get(cl, "/rules/new")
	if n := strings.Count(corps, `value="site:lyon"`); n != 1 {
		t.Errorf("site:lyon proposé %d fois", n)
	}
	if n := strings.Count(corps, `value="groupe:web"`); n != 1 {
		t.Errorf("groupe:web proposé %d fois", n)
	}
	// Sécurité : champ avec suggestions au lieu d'un menu de 35 machines.
	if _, corps, _ = b.get(cl, "/security"); !strings.Contains(corps, `list="ssh-machines"`) || strings.Contains(corps, `<select name="machine">`) {
		t.Error("adresses SSH : menu au lieu du champ avec suggestions")
	}
	// Dépendances : suggestions pour le parent.
	if _, corps, _ = b.get(cl, "/mute"); !strings.Contains(corps, `list="parents"`) || !strings.Contains(corps, `<datalist id="parents"><option value="web00">`) {
		t.Error("dépendances : pas de suggestions pour le parent")
	}
}
