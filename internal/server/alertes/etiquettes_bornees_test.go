// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// imbriquer : n fois label_replace autour de base, chacun avec texte.
func imbriquer(base, texte string, n int) string {
	for range n {
		base = fmt.Sprintf(`label_replace(%s, "b", "%s", "b", "(.*)")`, base, texte)
	}
	return base
}

func TestEtiquettesFabriquees(t *testing.T) {
	long := strings.Repeat("x", 1100)
	for _, expr := range []string{
		`label_join(m, "tout", "/", "a", "b", "c", "d", "e", "f", "g")`,
		`label_replace(m, "x", "$1$2$3", "y", "(a)(b)(c)")`,
		`label_replace(label_replace(label_replace(m, "a", "$1", "b", "(.*)"), "c", "$1", "a", "(.*)"), "d", "$1-$2", "c", "(.*)-(.*)")`,
		`m * on (instance) group_left (nom, site) label_replace(infos, "nom", "$1", "name", "(.*)")`,
		`count_values("version", m)`,
		`absent(m{instance="nas", job="node"})`,
		`absent(m{instance=~"` + long + `"})`, // un filtre « =~ » n'est pas recopié
		`sum by (instance) (rate(m[5m])) or label_replace(vector(0), "instance", "aucun", "", "")`,
		imbriquer("m", "$1", 20),
	} {
		if _, err := AnalyserExpr(expr); err != nil {
			t.Errorf("refusée : %s : %v", expr, err)
		}
	}
	for nom, expr := range map[string]string{
		"doublée":          imbriquer("m", "$1$1", 6),
		"jointe à soi":     `label_join(label_join(label_join(m,"b","","b","b","b","b"),"b","","b","b","b","b"),"b","","b","b","b","b")`,
		"texte long":       `label_replace(m, "b", "` + long + `", "", "")`,
		"filtre long":      `absent(m{b="` + long + `"})`,
		"filtre recopié":   `m * on () group_left (b) label_replace(absent(m{b="` + long[:300] + `"}), "b", "$1$1$1$1", "b", "(.*)")`,
		"ou, puis copiée":  imbriquer(`(m or label_replace(m, "b", "c", "", ""))`, "$1$1", 6),
		"sans effet":       imbriquer(`label_replace(m, "b", "c", "a", "jamais")`, "$1$1", 6),
		"beaucoup":         imbriquer("m", "$1", 1) + strings.Repeat(` + on () group_left (l1, l2, l3, l4, l5, l6, l7, l8, l9) m`, 1) + strings.Repeat(` + on () group_left (k1, k2, k3, k4, k5, k6, k7, k8, k9, j1, j2, j3, j4, j5, j6, j7, j8, j9, i1, i2, i3, i4, i5, i6) m`, 1),
		"valeurs par pas":  `count(last_over_time(count_values("v", vector(time()))[1h:1s]))`,
		"valeurs, dedans":  `max_over_time((sum(count_values("v", m)))[1h:1m])`,
		"dans une fenêtre": `last_over_time((` + imbriquer("m", "$1$1", 6) + `)[1h:1m])`,
	} {
		if _, err := AnalyserExpr(expr); err == nil {
			t.Errorf("%s : acceptée (%.120s)", nom, expr)
		}
	}
}

// Les tailles annoncées sont bien des maximums (calcul par le vrai moteur).
func TestEtiquettesFabriqueesReelles(t *testing.T) {
	db, t0 := tsdbTest(t), time.Now().Truncate(time.Minute)
	v := strings.Repeat("v", 100)
	ecrirePoints(t, db, labels.FromStrings("__name__", "m", "a", v, "b", v), t0.Add(-time.Minute), t0, time.Minute, func(time.Time) float64 { return 1 })
	l := NouveauLecteur(db, nil)
	for _, expr := range []string{
		`label_replace(m, "c", "$1-$2/$1", "a", "(v*)(v)")`,
		`label_join(label_replace(m, "c", "$1$1", "a", "(.*)"), "d", "--", "a", "b", "c")`,
		`label_replace(m, "b", "x", "a", "jamais")`,
		`m or label_replace(m, "b", "x", "", "")`,
		`m * on (a) group_left (c, b) label_replace(label_replace(m, "c", "${1}${1}x", "b", "(.*)"), "b", "y", "", "")`,
		imbriquer("m", "$1$1", 4),
		`count_values("n", m / 3)`,
		`absent(rien{a="1", b="22"})`,
	} {
		e, err := AnalyserExpr(expr)
		if err != nil {
			t.Fatalf("%s : %v", expr, err)
		}
		f, _ := etiquettesFabriquees(e, false)
		ech, err := l.Instant(context.Background(), expr, t0)
		if err != nil || len(ech) == 0 {
			t.Fatalf("%s : %v, %d séries", expr, err, len(ech))
		}
		for _, x := range ech {
			x.Etiquettes.Range(func(e labels.Label) {
				if m := f.de(e.Name); e.Name != "__name__" && len(e.Value) > m.copies*len(v)+m.texte {
					t.Errorf("%s : %s fait %d octets, %+v annoncé", expr, e.Name, len(e.Value), m)
				}
			})
		}
	}
}

// Courbe avec count_values : 100 pas au plus.
func TestPlageCompteValeurs(t *testing.T) {
	db, t0 := tsdbTest(t), time.Now().Truncate(time.Hour)
	ecrirePoints(t, db, labels.FromStrings("__name__", "m", "a", "1"), t0.Add(-6*time.Hour), t0, time.Minute, func(x time.Time) float64 { return float64(x.Unix()) })
	l := NouveauLecteur(db, nil)
	c, pas, err := l.Plage(context.Background(), `count_values("v", m)`, t0.Add(-6*time.Hour), t0, 15*time.Second)
	if err != nil || len(c) < 90 || len(c) > lecteurComptePas+1 || pas < 3*time.Minute {
		t.Errorf("%v : %d courbes, pas %s", err, len(c), pas)
	}
	if _, pas, err := l.Plage(context.Background(), `m`, t0.Add(-6*time.Hour), t0, 15*time.Second); err != nil || pas != 15*time.Second {
		t.Errorf("courbe ordinaire : %v, pas %s", err, pas)
	}
}

// Texte d'une règle au travail borné, et texte illisible montré tel quel
// (SPEC § 311).
func TestTexteRegleBorne(t *testing.T) {
	for _, txt := range []string{`{{ printf "%900000d" 1 }}`, `{{ range 1000000000 }}{{ end }}`} {
		m, err := compilerModele(txt)
		if err != nil {
			t.Fatal(err)
		}
		debut := time.Now()
		if got := remplir(m, txt, nil, 1); got != txt || time.Since(debut) > time.Second {
			t.Errorf("%s : %.40q en %s", txt, got, time.Since(debut))
		}
	}
	if got := remplir(nil, "{{ faux", nil, 1); got != "{{ faux" {
		t.Errorf("texte illisible : %q", got)
	}
}
