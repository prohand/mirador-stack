// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"mirador-stack/internal/server/notif"
)

// Inhibition sans PromQL (SPEC § 216) : listes → sélecteurs, et relecture.
func TestInhibSimple(t *testing.T) {
	for _, c := range []struct {
		vals                 url.Values
		source, cible, egals string
	}{
		{url.Values{"i_source": {"AgentMuet"}, "i_grav": {"warning", "info"}, "i_egales": {"instance"}},
			`{alertname="AgentMuet"}`, `{alertname=~".+", alertname!="AgentMuet", severity=~"warning|info"}`, "instance"},
		{url.Values{"i_source": {"SiteInjoignable"}, "i_regle": {"Ping"}, "i_egales": {"site"}, "i_autres": {"mesure, site"}},
			`{alertname="SiteInjoignable"}`, `{alertname="Ping"}`, "site,mesure"},
		{url.Values{"i_source": {"A"}, "i_grav": {"critical", "warning", "info"}},
			`{alertname="A"}`, `{alertname=~".+", alertname!="A"}`, ""},
	} {
		s := lireInhibSimple(c.vals)
		src, cib, eg, err := s.selecteurs()
		if err != nil || src != c.source || cib != c.cible || strings.Join(eg, ",") != c.egals {
			t.Errorf("%v → %q %q %q %v", c.vals, src, cib, eg, err)
			continue
		}
		// Relecture : mêmes sélecteurs.
		r, ok := decomposerInhibition(src, cib, eg)
		if !ok {
			t.Errorf("%q / %q non relue", src, cib)
			continue
		}
		s2, c2, e2, _ := r.selecteurs()
		if s2 != src || c2 != cib || !slices.Equal(e2, eg) {
			t.Errorf("relue autrement : %q %q %q", s2, c2, e2)
		}
	}
	for _, refus := range []url.Values{{}, {"i_source": {"A"}, "i_regle": {"A"}}, {"i_source": {"A"}, "i_grav": {"grave"}},
		{"i_source": {"A"}, "i_autres": {"pas bon"}}} {
		if _, _, _, err := lireInhibSimple(refus).selecteurs(); err == nil {
			t.Errorf("%v accepté", refus)
		}
	}
	// Écrites à la main : mode avancé.
	for _, x := range [][2]string{{`{alertname=~"Agent.*"}`, `{severity="info"}`}, {`{alertname="A"}`, `{instance="web1"}`},
		{`{alertname="A"}`, `{alertname=~".+"}`}, {`{alertname="A"}`, `{alertname="B", alertname!="A"}`}} {
		if _, ok := decomposerInhibition(x[0], x[1], nil); ok {
			t.Errorf("%q / %q relue dans les listes", x[0], x[1])
		}
	}
}

// Page : création par les listes, aperçu, modification relue.
func TestInhibitionListesPage(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	ctx := context.Background()
	csrf := b.csrf(c, "/mute")
	_, brut, _ := b.get(c, "/mute/preview?pour=inhibition&mode_cible=simple&i_source=AgentMuet&i_grav=info&i_egales=instance")
	var rep reponseApercu
	if err := json.Unmarshal([]byte(brut), &rep); err != nil || rep.Source != `{alertname="AgentMuet"}` || rep.Egales != "instance" ||
		!strings.Contains(rep.Cible, `severity="info"`) || !strings.Contains(rep.Texte, "pas en cours") {
		t.Errorf("aperçu : %s", brut)
	}
	b.post(c, "/mute", url.Values{"csrf": {csrf}, "action": {"inhibition"}, "mode_cible": {"simple"}, "i_source": {"AgentMuet"},
		"i_grav": {"warning", "info"}, "i_egales": {"instance"}, "source": {"ignoré en mode listes"}})
	is, _ := notif.ListerInhibitions(ctx, b.db)
	if len(is) != 1 || is[0].Source != `{alertname="AgentMuet"}` || is[0].Cible != `{alertname=~".+", alertname!="AgentMuet", severity=~"warning|info"}` ||
		!slices.Equal(is[0].Egales, []string{"instance"}) {
		t.Fatalf("inhibition : %+v", is)
	}
	id := strconv.FormatInt(is[0].ID, 10)
	_, corps, _ := b.get(c, "/mute?modifier=inhibition:"+id)
	_, sec, _ := strings.Cut(corps, "Modifier la règle de silence n°")
	sec, _, _ = strings.Cut(sec, "</details>")
	for _, attendu := range []string{`name="mode_cible" value="simple" checked`, `name="i_grav" value="warning" checked`, `name="i_grav" value="info" checked`,
		`name="i_egales" value="instance" checked`, `<option value="AgentMuet" selected>Agent muet</option>`} {
		if !strings.Contains(sec, attendu) {
			t.Errorf("modification : %q absent", attendu)
		}
	}
	if strings.Contains(sec, `name="i_grav" value="critical" checked`) {
		t.Error("gravité critique cochée à tort")
	}
}
