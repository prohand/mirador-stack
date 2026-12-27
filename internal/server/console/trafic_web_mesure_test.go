// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/server/alertes"
)

// Coût de la page Trafic web (SPEC § 219.11) : 10 machines × 5 sites,
// 7 jours de relevés toutes les 30 s (760 séries, 15 millions de
// points). Première ouverture de chaque période (sans cache), puis une
// seconde (cache des totaux, 20 s).
func TestCoutTraficWeb(t *testing.T) {
	if os.Getenv("MIRADOR_MESURE") == "" {
		t.Skip("mesure : MIRADOR_MESURE=1")
	}
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	var noms []string
	for i := 0; i < 10; i++ {
		noms = append(noms, fmt.Sprintf("web%02d", i))
	}
	b.machinesApprouvees(t, noms...)
	b.post(cl, "/settings/features", url.Values{"csrf": {b.csrf(cl, "/settings/features")}, "action": {"fonctions"}, "module_trafic_web": {"1"}})

	type serie struct {
		l labels.Labels
		n float64
	}
	var series []serie
	seaux := []string{"0.01", "0.025", "0.05", "0.1", "0.25", "0.5", "1", "2.5", "5", "10", "30", "+Inf"}
	for _, m := range noms {
		for s := 0; s < 5; s++ {
			site := fmt.Sprintf("site%d.exemple.fr", s)
			for i, cl := range []string{"2xx", "3xx", "4xx", "5xx"} {
				series = append(series, serie{labels.FromStrings("__name__", "mirador_web_requetes_total", "instance", m, "site", site, "serveur", "nginx", "classe", cl), []float64{90, 5, 4, 1}[i]})
			}
			for i, le := range seaux {
				series = append(series, serie{labels.FromStrings("__name__", "mirador_web_duree_secondes_bucket", "instance", m, "site", site, "serveur", "nginx", "le", le), 100 * math.Min(1, float64(i+1)/7)})
			}
			for _, sens := range []string{"envoye", "recu"} {
				series = append(series, serie{labels.FromStrings("__name__", "mirador_web_octets_total", "instance", m, "site", site, "serveur", "nginx", "sens", sens), 50000})
			}
		}
		series = append(series, serie{labels.FromStrings("__name__", "mirador_web_source_info", "instance", m, "source", "fichier:/var/log/nginx/access.log", "serveur", "nginx", "format", "combined", "etat", "lu", "duree", "1", "hote", "1"), 0})
	}
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	fin := b.h.maintenant()
	k := 0
	for ts := fin.Add(-7 * 24 * time.Hour); !ts.After(fin); ts = ts.Add(30 * time.Second) {
		app := db.Appender(context.Background())
		for _, s := range series {
			v := s.n * float64(k)
			if s.n == 0 {
				v = 1
			}
			_, _ = app.Append(0, s.l, ts.UnixMilli(), v)
		}
		if err := app.Commit(); err != nil {
			t.Fatal(err)
		}
		k++
	}
	b.c.lecteur = alertes.NouveauLecteur(db, nil)
	t.Logf("%d séries, %d points", len(series), len(series)*k)
	for _, p := range []string{"15min", "1h", "24h", "7j"} {
		var ms runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&ms)
		avant := ms.TotalAlloc
		d0 := time.Now()
		code, corps, _ := b.get(cl, "/web-traffic?periode="+p)
		froid := time.Since(d0)
		runtime.ReadMemStats(&ms)
		d1 := time.Now()
		b.get(cl, "/web-traffic?periode="+p)
		chaud := time.Since(d1)
		if code != 200 || !containsTW(corps, "site4.exemple.fr") || !containsTW(corps, "courbe=temps") || !containsTW(corps, "courbe=requetes") || containsTW(corps, "message erreur") {
			t.Errorf("%s : %d, page incomplète", p, code)
		}
		t.Logf("%-5s : 1re ouverture %4d ms (%5.1f Mo alloués), 2e %4d ms", p, froid.Milliseconds(), float64(ms.TotalAlloc-avant)/1e6, chaud.Milliseconds())
	}
	// Zoom : une heure, puis une demi-journée, dans la vue 7 jours (SPEC § 442).
	for _, h := range []int64{1, 12} {
		a := fin.Unix() - 86400
		d0 := time.Now()
		code, corps, _ := b.get(cl, fmt.Sprintf("/data/web-traffic?courbe=requetes&periode=7j&de=%d&a=%d", a-h*3600, a))
		if code != 200 || !containsTW(corps, "--erreur") {
			t.Errorf("zoom %d h : %d %.200s", h, code, corps)
		}
		t.Logf("zoom %2d h : %d ms, %d octets", h, time.Since(d0).Milliseconds(), len(corps))
	}
	// Pages rangées (SPEC § 219.15) : Sources, Réglages, et la page d'une
	// machine avec son onglet « Trafic web » (dernière heure, filtrée).
	for _, p := range []string{"/web-traffic/sources", "/settings/web-traffic", "/machines/web03"} {
		var ms runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&ms)
		avant := ms.TotalAlloc
		d0 := time.Now()
		code, _, _ := b.get(cl, p)
		froid := time.Since(d0)
		runtime.ReadMemStats(&ms)
		d1 := time.Now()
		b.get(cl, p)
		chaud := time.Since(d1)
		if code != 200 {
			t.Errorf("%s : %d", p, code)
		}
		t.Logf("%-22s : 1re ouverture %4d ms (%5.1f Mo alloués), 2e %4d ms", p, froid.Milliseconds(), float64(ms.TotalAlloc-avant)/1e6, chaud.Milliseconds())
	}
}

func containsTW(s, x string) bool { return strings.Contains(s, x) }
