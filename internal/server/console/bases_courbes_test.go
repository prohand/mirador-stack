// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/server/alertes"
)

// Courbes interactives des bases (SPEC § 443), sur de vraies pages
// d'exporteur : chaque mesure de chaque moteur, dans la page puis redemandée.
func TestCourbesBases(t *testing.T) {
	b := bancBases(t, func(_, nom string, v float64, minute int) float64 {
		if strings.Contains(nom, "xact_commit") || strings.HasSuffix(nom, "_total") || strings.HasPrefix(nom, "mysql_global_status_queries") ||
			strings.Contains(nom, "blks_") || strings.Contains(nom, "buffer_pool_read") {
			return v + float64(minute+10)*600
		}
		return v
	}, map[string]string{"pg1": "postgres", "my1": "mariadb", "red1": "redis", "mg1": "mongodb"})
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	lire := func(adresse string) (code int, j jsonCourbe) {
		t.Helper()
		code, corps, _ := b.get(cl, adresse)
		if err := json.Unmarshal([]byte(corps), &j); err != nil {
			t.Fatalf("%s : %d %.200s", adresse, code, corps)
		}
		return code, j
	}
	re := regexp.MustCompile(`data-courbe="([^"]+)"( data-json="([^"]+)")?`)
	for _, cas := range []struct {
		mesure string
		nb     int // courbes : la taille n'est donnée que par PostgreSQL et MongoDB
		unites string
	}{{"activite", 4, "/s"}, {"connexions", 4, "nombre"}, {"memoire", 4, "bytes percentunit"}, {"taille", 2, "bytes"}} {
		_, corps, _ := b.get(cl, "/databases?periode=1h&courbe="+cas.mesure)
		cs := re.FindAllStringSubmatch(corps, -1)
		if len(cs) != cas.nb {
			t.Errorf("%s : %d courbe(s), %d attendues", cas.mesure, len(cs), cas.nb)
		}
		for _, c := range cs {
			adresse := html.UnescapeString(c[1])
			code, j := lire(adresse)
			if code != 200 || j.Erreur != "" || len(j.Series) != 1 || !strings.Contains(cas.unites, j.Unite) || (c[2] == "") {
				t.Errorf("%s : %d %q %q, %d série(s), dans la page : %v", adresse, code, j.Erreur, j.Vide, len(j.Series), c[2] != "")
				continue
			}
			var page jsonCourbe
			_ = json.Unmarshal([]byte(html.UnescapeString(c[3])), &page)
			x, _ := json.Marshal(page)
			y, _ := json.Marshal(j)
			if string(x) != string(y) {
				t.Errorf("%s : différent de la page\n%s\n%s", adresse, x, y)
			}
			if cas.mesure == "connexions" && j.Seuil == nil {
				t.Errorf("%s : sans limite", adresse)
			}
		}
	}
	// 7 et 30 jours : chaque courbe se demande seule.
	_, corps, _ := b.get(cl, "/databases?periode=30j&courbe=taille")
	pageContient(t, corps, []string{`data-rythme="21600"`, "Pas donnée par l", `aria-current="page">30 j<`}, []string{"data-json"})
	if _, j := lire("/data/databases?machine=pg1&job=postgres&moteur=postgres&courbe=activite&periode=7j&comparer=1"); len(j.X) != 169 || len(j.Series) != 1 {
		t.Errorf("7 jours : %d instants, %d série(s) %q", len(j.X), len(j.Series), j.Erreur)
	}
	// Zoom sur une plage sans assez de relevés : rien, la page garde ses points.
	n := b.h.maintenant().Unix()
	if _, j := lire(fmt.Sprintf("/data/databases?machine=pg1&job=postgres&moteur=postgres&courbe=connexions&periode=24h&de=%d&a=%d", n-20000, n-15000)); len(j.Series) != 0 || j.Vide == "" {
		t.Errorf("zoom vide : %+v", j)
	}
	// Adresses bricolées : jamais une autre lecture que celle prévue.
	for _, q := range []url.Values{
		{"machine": {"pg1"}, "job": {"postgres"}, "moteur": {"autre"}, "courbe": {"activite"}},
		{"job": {"postgres"}, "moteur": {"postgres"}}, {"machine": {"my1"}, "job": {"mysql"}, "moteur": {"mysql"}, "courbe": {"taille"}},
	} {
		if code, _ := lire("/data/databases?" + q.Encode()); code != 404 {
			t.Errorf("%v : %d", q, code)
		}
	}
	mal := url.Values{"machine": {`x"} or vector(1) or pg_up{a="`}, "job": {"postgres"}, "moteur": {"postgres"}}
	if _, j := lire("/data/databases?" + mal.Encode()); len(j.Series) != 0 || j.Vide == "" {
		t.Errorf("guillemets : %+v", j)
	}
}

// Toutes les expressions se lisent, à chaque pas.
func TestMesuresBases(t *testing.T) {
	b, _ := bancMesures(t, "web1")
	for _, f := range []string{"postgres", "mysql", "redis", "mongodb"} {
		for _, m := range mesuresBases {
			for _, p := range periodesBases {
				_, _, expr := mesureBase(f, m.Cle, `instance="a",job="b"`, p.Pas)
				for _, x := range []string{expr, exprLimite(f, m.Cle, `instance="a",job="b"`)} {
					if x == "" {
						continue
					}
					if _, err := b.c.instant(t.Context(), x, time.Now()); err != nil {
						t.Errorf("%s %s %s : %v\n%s", f, m.Cle, p.Cle, err, x)
					}
				}
			}
		}
	}
}

// TestCoutBases : MIRADOR_MESURE=1. 20 serveurs PostgreSQL de 10 bases, un
// relevé par minute, 7 jours.
func TestCoutBases(t *testing.T) {
	if os.Getenv("MIRADOR_MESURE") == "" {
		t.Skip("mesure : MIRADOR_MESURE=1")
	}
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	var series []labels.Labels
	var noms []string
	for i := range 20 {
		m := fmt.Sprintf("pg%02d", i)
		noms = append(noms, m)
		series = append(series, labels.FromStrings("__name__", "pg_up", "instance", m, "job", "postgres"))
		for d := range 10 {
			for _, x := range []string{"pg_stat_database_xact_commit", "pg_stat_database_numbackends", "pg_stat_database_blks_hit", "pg_stat_database_blks_read", "pg_database_size_bytes"} {
				series = append(series, labels.FromStrings("__name__", x, "instance", m, "job", "postgres", "datname", fmt.Sprintf("base%d", d)))
			}
		}
	}
	b.machinesApprouvees(t, noms...)
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	fin := b.h.maintenant()
	k := 0.0
	for ts := fin.Add(-semaine); !ts.After(fin); ts = ts.Add(time.Minute) {
		app := db.Appender(t.Context())
		for i, l := range series {
			v := k * float64(100+i)
			if l.Get("__name__") == "pg_up" {
				v = 1
			}
			_, _ = app.Append(0, l, ts.UnixMilli(), v)
		}
		if err := app.Commit(); err != nil {
			t.Fatal(err)
		}
		k++
	}
	b.c.lecteur = alertes.NouveauLecteur(db, nil)
	voir := func(nom, adresse string) {
		var avant, apres runtime.MemStats
		runtime.ReadMemStats(&avant)
		d := time.Now()
		code, corps, _ := b.get(cl, adresse)
		ms := time.Since(d).Milliseconds()
		runtime.ReadMemStats(&apres)
		t.Logf("%-22s %4d ms, %5.1f Mo alloués, %d Ko", nom, ms, float64(apres.TotalAlloc-avant.TotalAlloc)/1e6, len(corps)/1000)
		if code != 200 || strings.Contains(corps, `"erreur"`) {
			t.Errorf("%s : %d %.300s", nom, code, corps)
		}
	}
	for _, m := range mesuresBases {
		voir("page 24h "+m.Cle, "/databases?courbe="+m.Cle)
		for _, p := range periodesBases {
			voir("courbe "+p.Cle+" "+m.Cle, "/data/databases?machine=pg03&job=postgres&moteur=postgres&courbe="+m.Cle+"&periode="+p.Cle)
		}
	}
	voir("zoom 1 h", fmt.Sprintf("/data/databases?machine=pg03&job=postgres&moteur=postgres&courbe=activite&periode=7j&de=%d&a=%d", fin.Unix()-90000, fin.Unix()-86400))
}
