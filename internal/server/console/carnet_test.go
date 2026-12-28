// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/flotte"
)

// SPEC § 498 : noter, refus, repères des courbes, Événements, page d'une
// alerte, renommage et suppression, compte en lecture.
func TestCarnetInterventions(t *testing.T) {
	b, _ := bancMesures(t, "web1", "web2")
	c, _ := b.premierAdmin("admin", mdpAdmin)
	m := b.h.maintenant()
	poster := func(nom string, champs ...string) {
		t.Helper()
		v := url.Values{"csrf": {b.csrf(c, "/machines/"+nom)}}
		for i := 0; i < len(champs); i += 2 {
			v.Set(champs[i], champs[i+1])
		}
		b.post(c, "/machines/"+nom, v)
	}
	page := func(u string) string { _, s, _ := b.get(c, u); return s }
	quand := func(d time.Duration) string { return m.Add(d).In(fuseau.Load()).Format(formatChamp) }

	poster("web1", "action", "carnet", "carnet_le", quand(-2*time.Hour), "carnet_texte", "disque 2 <changé>")
	poster("web1", "action", "carnet", "carnet_le", quand(48*time.Hour), "carnet_texte", "demain peut-être")
	if s := page("/machines/web1"); !strings.Contains(s, "dans le futur") || !strings.Contains(s, `value="demain peut-être"`) || !strings.Contains(s, "disque 2 &lt;changé&gt;") {
		t.Error("ligne absente, refus pas dit ou saisie perdue")
	}
	pageContient(t, page("/machines/web2"), []string{`id="carnet"`}, []string{"disque 2"})
	// Événements : l'intervention, sans son double du journal d'audit.
	pageContient(t, page("/events"), []string{"disque 2 &lt;changé&gt; (admin)", "/machines/web1#carnet"}, []string{"noté au carnet", "notée au carnet"})
	pageContient(t, page("/events?type=intervention&machine=web2"), nil, []string{"disque 2"})
	pageContient(t, page("/audit"), []string{"Intervention notée au carnet de web1"}, []string{"disque 2"})
	a := b.c.annotationsMachine(t.Context(), "web1", m.Add(-6*time.Hour), m)
	if a == nil || len(a.Evenements) != 1 || !strings.HasPrefix(a.Evenements[0].Nom, "disque 2") {
		t.Errorf("repères : %+v", a)
	}
	if l := b.c.changementsAvantAlerte(t.Context(), "web1", m.Add(-time.Hour), i18n.FR); len(l) != 1 || l[0].Titre != "Intervention" || l[0].Ecart == "" {
		t.Errorf("avant une alerte : %+v", l)
	}

	// Renommée : le carnet suit. Une ligne ne se retire que depuis sa machine.
	if err := flotte.Renommer(t.Context(), b.db, "web1", "srv1", "admin", m); err != nil {
		t.Fatal(err)
	}
	poster("web2", "action", "carnet_retirer", "ligne", "1")
	pageContient(t, page("/machines/srv1"), []string{"disque 2 &lt;changé&gt;"}, nil)
	poster("srv1", "action", "carnet_retirer", "ligne", "1")
	pageContient(t, page("/machines/srv1"), nil, []string{"disque 2 &lt;changé&gt;"})

	for _, texte := range []string{"", "  ", strings.Repeat("a", flotte.InterventionMax+1), "a\x00b"} {
		if flotte.NoterIntervention(t.Context(), b.db, "srv1", texte, m, "admin", m) == nil {
			t.Errorf("accepté : %.10q", texte)
		}
	}
	if flotte.NoterIntervention(t.Context(), b.db, "inconnue", "x", m, "admin", m) == nil {
		t.Error("machine inconnue acceptée")
	}
}
