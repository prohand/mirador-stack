// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"strings"
	"testing"

	"mirador-stack/internal/server/alertes"
)

// Marge de retour saisie dans le formulaire (SPEC § 224.11) : virgule
// acceptée, relue dans le formulaire, refusée sur une règle sans
// comparaison.
func TestFormulaireMargeRetour(t *testing.T) {
	b := nouveauBanc(t)
	c, secret := b.premierAdmin("admin", mdpAdmin)
	csrf := b.csrf(c, "/account")
	champs := func(expr, marge string) url.Values {
		return url.Values{"csrf": {csrf}, "nouvelle": {"1"}, "nom": {"CpuTest"}, "groupe": {"test"},
			"expr": {expr}, "intervalle": {"1m"}, "gravite": {"warning"}, "active": {"1"},
			"marge_retour": {marge}, "code": {b.code(secret)}}
	}
	// Refus : « up » n'est pas une comparaison.
	_, corps, _ := b.post(c, "/rules/save", champs(`up`, "5"))
	if !strings.Contains(corps, "marge de retour impossible") {
		t.Error("marge acceptée sur une règle sans comparaison")
	}
	b.post(c, "/rules/save", champs(`cpu_test > 90`, "2,5"))
	rs, err := alertes.ListerRegles(t.Context(), b.c.db)
	if err != nil {
		t.Fatal(err)
	}
	var trouvee *alertes.Regle
	for i := range rs {
		if rs[i].Nom == "CpuTest" {
			trouvee = &rs[i]
		}
	}
	if trouvee == nil || trouvee.MargeRetour != 2.5 {
		t.Fatalf("règle enregistrée : %+v", trouvee)
	}
	_, corps, _ = b.get(c, "/rules/edit/CpuTest")
	if !strings.Contains(corps, `name="marge_retour" value="2.5"`) {
		t.Error("marge non relue dans le formulaire")
	}
}
