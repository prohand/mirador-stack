// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/stockage"
	"mirador-stack/internal/server/stockage/journaux"
)

// Histogramme de toute la période (SPEC § 334) : la page s'arrête aux 2 000
// lignes les plus récentes, puis demande le compte complet.
func TestHistogrammeLogsTouteLaPeriode(t *testing.T) {
	b := nouveauBanc(t)
	jx, err := journaux.Ouvrir(journaux.Options{Dossier: t.TempDir(), Maintenant: b.h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = jx.Fermer() })
	b.c.opt.Logs = jx
	m := b.h.maintenant()
	// 100 lignes (dont 10 erreurs, 20 avertissements) par heure sur 20 h, puis
	// 2 500 lignes dans les 10 dernières minutes.
	var ls []stockage.Ligne
	for h := 23; h > 3; h-- {
		for i := range 100 {
			n := "info"
			if i < 10 {
				n = "err"
			} else if i < 30 {
				n = "warning"
			}
			ls = append(ls, stockage.Ligne{T: m.Add(-time.Duration(h)*time.Hour + time.Duration(i)*time.Second).UnixMilli(), Msg: fmt.Sprintf("ligne %d", i),
				Champs: map[string]string{"host": "web1", "level": n}})
		}
	}
	for i := range 2500 {
		ls = append(ls, stockage.Ligne{T: m.Add(-10*time.Minute + time.Duration(i)*200*time.Millisecond).UnixMilli(), Msg: "rafale", Champs: map[string]string{"host": "web1", "level": "info"}})
	}
	if err := jx.Ecrire(context.Background(), ls); err != nil {
		t.Fatal(err)
	}
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	barre := regexp.MustCompile(`<title>[^<]*: [1-9][^<]*ligne`)
	_, corps, _ := b.get(cl, "/logs?periode=24h&host=web1")
	x := regexp.MustCompile(`data-histo-suite="([^"]+)"`).FindStringSubmatch(corps)
	if x == nil {
		t.Fatal("adresse du compte complet absente de la page")
	}
	if n := len(barre.FindAllString(corps, -1)); n > 2 {
		t.Errorf("page : %d barres, 1 ou 2 attendues (lignes récentes seulement)", n)
	}
	code, frag, _ := b.get(cl, html.UnescapeString(x[1]))
	if code != 200 || !strings.Contains(frag, "<b>4\u202f500</b>") && !strings.Contains(frag, "<b>"+nombreLisible(4500)+"</b>") {
		t.Fatalf("compte complet : %d, 4 500 lignes attendues\n%.600s", code, frag)
	}
	if n := len(barre.FindAllString(frag, -1)); n < 20 {
		t.Errorf("compte complet : %d barres, 20 au moins attendues", n)
	}
	if !strings.Contains(frag, `data-niveaux="`+nombreLisible(4500)+`|600|200"`) || strings.Contains(frag, "résultat partiel") || strings.Contains(frag, "Trop de lignes") {
		t.Errorf("nombres des niveaux ou note : %.400s", frag)
	}
	// Mêmes filtres que la page.
	if _, frag, _ = b.get(cl, "/data/log-histogram?periode=24h&host=web1&level="+url.QueryEscape("err+")); !strings.Contains(frag, `data-niveaux="||200"`) {
		t.Errorf("erreurs seulement : %.400s", frag)
	}
	// Tout tient dans la page : rien à redemander.
	if _, corps, _ = b.get(cl, "/logs?periode=24h&level="+url.QueryEscape("err+")); strings.Contains(corps, "data-histo-suite") {
		t.Error("compte complet demandé pour rien")
	}
	if code, _, _ = b.get(cl, "/data/log-histogram?periode=24h&sans=inconnu:x"); code != 400 {
		t.Errorf("filtre invalide : %d", code)
	}
	if code, _, _ = b.get(b.client(), "/data/log-histogram?periode=24h"); code == 200 {
		t.Error("compte donné sans être connecté")
	}
}
