// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"mirador-stack/internal/i18n"
)

// Trafic web en anglais (SPEC § 509) : « 20.8 MB » et « 1.1 % », jamais
// « 20,8 Mo » ni « 1,1 % ». En français, rien ne change.
func TestTraficWebValeursEnAnglais(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "vps", "web1")
	b.metriquesSimulees(t, seriesTraficWebTest())
	v := url.Values{"csrf": {b.csrf(cl, "/settings/features")}, "action": {"fonctions"}, "module_docker": {"1"}, "module_trafic_web": {"1"}}
	if code, _, _ := b.post(cl, "/settings/features", v); code != http.StatusSeeOther {
		t.Fatalf("module : %d", code)
	}
	texteDe := func(chemin string) string {
		t.Helper()
		code, corps, _ := b.get(cl, chemin)
		if code != http.StatusOK {
			t.Fatalf("%s : %d", chemin, code)
		}
		_, corps, _ = strings.Cut(corps, "<main")
		corps = reScript.ReplaceAllString(corps, " ")
		return strings.Join(strings.Fields(reBalise.ReplaceAllString(corps, " ")), " ")
	}
	virguleFR := regexp.MustCompile(`\d,\d{1,2}\b[^.]`)
	uniteFR := regexp.MustCompile(`\d (Ko|Mo|Go|To|octets?)\b`)
	fr := texteDe("/web-traffic?periode=1h")
	if !virguleFR.MatchString(fr) || !uniteFR.MatchString(fr) {
		t.Fatalf("français : virgule et « Mo » attendus : %.600s", fr)
	}
	b.post(cl, "/account/language", url.Values{"csrf": {b.csrf(cl, "/account")}, "langue": {"en"}, "retour": {"/"}})
	for _, chemin := range []string{"/web-traffic?periode=1h", "/web-traffic?periode=24h", "/web-traffic/sources"} {
		en := texteDe(chemin)
		for _, re := range []*regexp.Regexp{virguleFR, uniteFR} {
			if x := re.FindAllString(en, 5); x != nil {
				t.Errorf("%s : écrit à la française : %q", chemin, x)
			}
		}
	}
}

func TestAuditCaracteresEnAnglais(t *testing.T) {
	for fr, en := range map[string]string{"37 caractères": "37 characters", "mes caractères": "mes caractères"} {
		if x := valeurAuditL(i18n.EN, fr); x != en {
			t.Errorf("%q : %q", fr, x)
		}
	}
}
