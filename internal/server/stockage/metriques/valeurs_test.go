// SPDX-License-Identifier: GPL-3.0-or-later

package metriques

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/stockage"
)

// lisible : relit chaque texte en entier ; faux si sa mémoire n'est plus là.
func lisible(l []string) (ok bool) {
	defer debug.SetPanicOnFault(debug.SetPanicOnFault(true))
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	n := 0
	for _, v := range l {
		for i := range len(v) {
			n += int(v[i])
		}
	}
	return n > 0
}

// TestValeursApresFermeture (SPEC § 537) : plantage du 29/12. Les noms de
// machines gardés 10 s pointaient dans un bloc effacé entre-temps.
func TestValeursApresFermeture(t *testing.T) {
	h := nouvelleHorloge(t0)
	m := ouvrir(t, t.TempDir(), h)
	ferme := false
	defer func() {
		if !ferme {
			_ = m.Fermer()
		}
	}()
	// « partie » n'est que dans les premiers blocs, plus en mémoire.
	for i := range 12 * 60 {
		d := time.Duration(i) * time.Minute
		l := []stockage.Serie{serie("a", "pc", pt(d, 1))}
		if i < 60 {
			l = append(l, serie("a", "partie", pt(d, 1)))
		}
		if err := m.Ecrire(ctx, l); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.brut.Compact(ctx); err != nil {
		t.Fatal(err)
	}
	debut, fin := t0.UnixMilli(), t0.Add(2*time.Hour).UnixMilli()
	// Ancienne façon : textes prêtés par le bloc.
	q, _, err := m.Interroger(debut, fin)
	if err != nil {
		t.Fatal(err)
	}
	pretes, _, err := q.LabelValues(ctx, "instance", nil)
	if err != nil || q.Close() != nil || !lisible(pretes) {
		t.Fatal("lecture ordinaire en échec", err)
	}
	copies, err := m.Valeurs(ctx, "instance", debut, fin)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Fermer(); err != nil { // comme un bloc effacé : sa mémoire est rendue
		t.Fatal(err)
	}
	ferme = true
	if lisible(pretes) {
		t.Error("les textes prêtés restent lisibles : ce test ne reproduit plus le plantage")
	}
	if !lisible(copies) || strings.Join(copies, " ") != "partie pc" {
		t.Error("noms perdus après la fermeture")
	}
}

// TestResultatsApresFermeture (SPEC § 537) : séries, courbes et valeurs
// gardées par les pages et les alertes ne dépendent plus de la base.
func TestResultatsApresFermeture(t *testing.T) {
	m := ouvrir(t, t.TempDir(), nouvelleHorloge(t0))
	for i := range 12 * 60 {
		d := time.Duration(i) * time.Minute
		if err := m.Ecrire(ctx, []stockage.Serie{serie("a", "machine-un", pt(d, 1)), serie("a", "machine-deux", pt(d, 2))}); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.brut.Compact(ctx); err != nil {
		t.Fatal(err)
	}
	var textes []string
	debut, fin := t0.Add(30*time.Minute), t0.Add(90*time.Minute) // dans un bloc
	lues, err := m.Lire(ctx, debut.UnixMilli(), fin.UnixMilli(), toutLir, nom("a"))
	if err != nil || len(lues) != 2 {
		t.Fatal(len(lues), err)
	}
	for _, s := range lues {
		for _, l := range s.Labels {
			textes = append(textes, l.Nom, l.Valeur)
		}
	}
	lect := alertes.NouveauLecteur(m.Requetes(), nil)
	for _, expr := range []string{`a`, `rate(a[10m])`, `sum by (instance) (a)`, `topk(1, a)`, `a or on (instance) a`,
		`label_replace(a, "b", "$1", "instance", "(.*)")`, `label_join(a, "b", "", "instance")`,
		`count_values("v", a)`, `max_over_time(a[10m])`, `a{instance=~"machine.*"} * on (instance) group_left () a`} {
		ech, err := lect.Instant(ctx, expr, fin)
		if err != nil || len(ech) == 0 {
			t.Fatal(expr, len(ech), err)
		}
		for _, e := range ech {
			textes = append(textes, e.Etiquettes.String())
			e.Etiquettes.Range(func(l labels.Label) { textes = append(textes, l.Name, l.Value) })
		}
		cs, _, err := lect.Plage(ctx, expr, debut, fin, time.Minute)
		if err != nil || len(cs) == 0 {
			t.Fatal(expr, len(cs), err)
		}
		for _, c := range cs {
			c.Etiquettes.Range(func(l labels.Label) { textes = append(textes, l.Name, l.Value) })
		}
	}
	if err := m.Fermer(); err != nil {
		t.Fatal(err)
	}
	for i := range textes {
		if textes[i] != "" && !lisible(textes[i:i+1]) {
			t.Fatalf("texte n° %d perdu après la fermeture", i)
		}
	}
}

// TestValeursSeulement : hors de ce paquet, une liste de valeurs se lit par
// Valeurs. Exception : historique_noms.go, qui s'en sert pendant la requête.
func TestValeursSeulement(t *testing.T) {
	vus := 0
	err := filepath.WalkDir("../../..", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		vus++
		if b := filepath.Base(p); b == "historique_noms.go" || b == "metriques.go" {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if s := string(b); strings.Contains(s, ".LabelValues(") || strings.Contains(s, ".LabelNames(") {
			t.Errorf("%s : utiliser metriques.Valeurs (textes à copier avant Close)", p)
		}
		return nil
	})
	if err != nil || vus < 300 {
		t.Fatal(vus, err)
	}
}
