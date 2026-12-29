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
