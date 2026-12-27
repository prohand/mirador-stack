// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"fmt"
	"html"
	"math"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
)

// Courbes interactives (SPEC § 442) : données posées dans la page, les mêmes
// que celles redemandées, et plus de points quand on zoome.
func TestCourbesTraficWeb(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "web1", "vps")
	b.metriquesSimulees(t, seriesTraficWebTest())
	if code, _, _ := b.get(cl, "/data/web-traffic?courbe=requetes"); code != 404 {
		t.Errorf("fonction coupée : %d, 404 attendu", code)
	}
	b.post(cl, "/settings/features", url.Values{"csrf": {b.csrf(cl, "/settings/features")}, "action": {"fonctions"}, "module_trafic_web": {"1"}})
	lire := func(adresse string) (j jsonCourbe) {
		t.Helper()
		code, corps, _ := b.get(cl, adresse)
		if err := json.Unmarshal([]byte(corps), &j); err != nil || code != 200 || j.Erreur != "" {
			t.Fatalf("%s : %d %v %q", adresse, code, err, j.Erreur)
		}
		return j
	}
	reCourbe := regexp.MustCompile(`data-courbe="([^"]+)" data-json="([^"]+)"( data-rythme="600")?( data-fin)?`)
	for _, periode := range []string{"1h", "24h"} {
		_, corps, _ := b.get(cl, "/web-traffic?periode="+periode)
		cs := reCourbe.FindAllStringSubmatch(corps, -1)
		if len(cs) != 2 {
			t.Fatalf("%s : %d courbe(s)", periode, len(cs))
		}
		for _, c := range cs {
			if (c[4] != "") != (periode == "24h") || (c[3] != "") != (periode == "24h") {
				t.Errorf("%s : attributs %q %q", periode, c[3], c[4])
			}
			var page jsonCourbe
			if err := json.Unmarshal([]byte(html.UnescapeString(c[2])), &page); err != nil {
				t.Fatal(err)
			}
			a, _ := json.Marshal(page)
			r, _ := json.Marshal(lire(html.UnescapeString(c[1])))
			if string(a) != string(r) {
				t.Errorf("%s : %s différent de la page", periode, c[1])
			}
			if len(page.Series) == 0 || len(page.X) != len(page.Series[0].V) {
				t.Errorf("%s : %d série(s), %d instants", periode, len(page.Series), len(page.X))
			}
		}
	}
	j := lire("/data/web-traffic?courbe=requetes&periode=1h")
	couleurs := map[string]string{}
	for _, s := range j.Series {
		couleurs[s.Nom] = s.Couleur
	}
	if !j.Empile || couleurs["5xx"] != "--erreur" || couleurs["2xx"] != "--ok" {
		t.Errorf("couleurs : %v, empilé %v", couleurs, j.Empile)
	}
	// Une heure de la vue 24 h : un point par minute au lieu de six points.
	a := b.h.maintenant().Truncate(10*time.Minute).Unix() - 3600
	for _, courbe := range []string{"requetes", "temps"} {
		z := lire(fmt.Sprintf("/data/web-traffic?courbe=%s&periode=24h&de=%d&a=%d", courbe, a-3600, a))
		if len(z.X) < 60 || z.X[1]-z.X[0] != 60 || z.X[0] > a-3600 || z.X[len(z.X)-1] < a {
			t.Errorf("zoom %s : %d points de %d à %d", courbe, len(z.X), z.X[0], z.X[len(z.X)-1])
		}
		if courbe == "requetes" {
			large := lire("/data/web-traffic?courbe=requetes&periode=24h")
			if x, y := totalFin(z), totalFin(large); math.Abs(x-y) > 0.1*y {
				t.Errorf("zoom : %.1f req/min, %.1f dans la vue entière", x, y)
			}
		}
	}
}

// totalFin : somme des séries à l'avant-dernier instant.
func totalFin(j jsonCourbe) (v float64) {
	for _, s := range j.Series {
		if x := s.V[len(s.V)-2]; x != nil {
			v += *x
		}
	}
	return v
}

// Trop de trous : pas de zoom fin (ils passeraient pour « aucune requête »).
func TestZoomTraficWebTrous(t *testing.T) {
	grille := []int64{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	if !couvreTW([]alertes.Courbe{{T: []int64{0, 1, 2, 3, 4}}, {T: []int64{4, 5, 6, 7, 8}}}, grille) {
		t.Error("9 instants sur 10 : à montrer")
	}
	if couvreTW([]alertes.Courbe{{T: []int64{2, 3, 4, 5, 6, 7, 8, 9}}}, grille) || couvreTW(nil, grille) {
		t.Error("trous montrés comme « aucune requête »")
	}
	j := jsonRequetesTW(&req{}, []int64{1000, 2000, 3000}, []alertes.Courbe{{Etiquettes: labels.FromStrings("classe", "2xx"), T: []int64{1000, 2000}, V: []float64{5, 0}}})
	if v := j.Series[0].V; v[0] == nil || *v[0] != 5 || v[1] == nil || *v[1] != 0 || v[2] != nil {
		t.Error("instant sans relevé : vide attendu, pas zéro")
	}
}

// Bornes d'un zoom : jamais hors de la période, jamais trop de points.
func TestZoomTraficWeb(t *testing.T) {
	p := periodeDeTW("7j")
	fin := time.Unix(1_800_000_000, 0).Truncate(p.Pas)
	debut := fin.Add(-p.Duree)
	for _, cas := range []struct {
		de, a int64
		pas   time.Duration
		ok    bool
	}{
		{fin.Unix() - 3600, fin.Unix(), time.Minute, true},
		{fin.Unix() - 86400, fin.Unix() - 3600, 30 * time.Minute, true},
		{fin.Unix() - 5, fin.Unix() - 4, time.Minute, true},
		{0, 1 << 60, time.Hour, true},
		{fin.Unix() + 10, fin.Unix() + 20, time.Hour, false},
		{20, 10, time.Hour, false}, {1, 2, time.Hour, false},
	} {
		d, f, pas, ok := zoomTW(url.Values{"de": {fmt.Sprint(cas.de)}, "a": {fmt.Sprint(cas.a)}}, p, debut, fin)
		if ok != cas.ok || pas != cas.pas {
			t.Errorf("%d-%d : pas %s, ok %v", cas.de, cas.a, pas, ok)
		}
		if n := len(grilleTW(d, f, pas)); n < 2 || n > 7*24+2 || d.Before(debut.Add(-pas)) || f.After(fin) {
			t.Errorf("%d-%d : %d points, de %s à %s", cas.de, cas.a, n, d, f)
		}
	}
	if _, _, _, ok := zoomTW(url.Values{"de": {strings.Repeat("9", 40)}, "a": {"x"}}, p, debut, fin); ok {
		t.Error("zoom illisible accepté")
	}
}
