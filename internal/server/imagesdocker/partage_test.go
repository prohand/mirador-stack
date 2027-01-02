// SPDX-License-Identifier: GPL-3.0-or-later

package imagesdocker

import (
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/base"
)

// Une machine annonce 400 images, d'autres noms à chaque tour : elle ne prend ni
// les 300 places ni les 4 demandes par minute des autres (SPEC § 625), et la liste
// gardée en base reste bornée.
func TestPartageParMachine(t *testing.T) {
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := base.Migrer(t.Context(), db, ""); err != nil {
		t.Fatal(err)
	}
	l := faux{}
	s := &Suivi{DB: db, Lecteur: l, Journal: slog.New(slog.DiscardHandler), Client: &http.Client{Transport: &registre{}}}
	t0 := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	images := func(tour int) (es []alertes.Echantillon) {
		ct := func(m, image string) {
			es = append(es, alertes.Echantillon{Etiquettes: labels.FromStrings("instance", m, "name", "c", "image", image, "image_id", emp("1")), Valeur: 1})
		}
		for i := range 400 {
			ct("bavarde", fmt.Sprintf("a%d-%d:1", tour, i))
		}
		for i := range 4 {
			ct("m1", fmt.Sprintf("m1-%d:1", i))
			ct("m2", fmt.Sprintf("m2-%d:1", i))
		}
		return es
	}
	var m map[string]Publiee
	for i := range 4 {
		l[exprImages] = images(i)
		if err := s.Tour(t.Context(), t0.Add(time.Duration(i)*time.Minute), func() bool { return true }); err != nil {
			t.Fatal(err)
		}
	}
	if m, err = Lire(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"m1", "m2"} {
		for i := range 4 {
			if k := fmt.Sprintf("%s-%d:1", q, i); m[k].Erreur != pasPubliee {
				t.Errorf("%s pas demandée au registre : %+v", k, m[k])
			}
		}
	}
	// Liste gardée : bornée, et les images qui tournent restent.
	for i := range 3000 {
		m[fmt.Sprintf("vieille-%d:1", i)] = Publiee{Essai: t0.Unix() - 3600}
	}
	if err := ecrire(t.Context(), db, m, t0); err != nil {
		t.Fatal(err)
	}
	if err := s.Tour(t.Context(), t0.Add(5*time.Minute), func() bool { return true }); err != nil {
		t.Fatal(err)
	}
	if m, err = Lire(t.Context(), db); err != nil || len(m) > 2*maxImages+parTour || m["m1-3:1"].Essai == 0 {
		t.Errorf("liste gardée : %d images, %v, %+v", len(m), err, m["m1-3:1"])
	}
}

func TestPartager(t *testing.T) {
	m := map[string][]string{"a": {"x"}, "b": {"x"}, "c": {"x", "y"}, "d": {"y"}, "e": {"z"}}
	for n, attendu := range []string{"[]", "[a]", "[a c]", "[a c e]", "[a c e b]", "[a b c d e]", "[a b c d e]"} {
		if got := fmt.Sprint(partager([]string{"a", "b", "c", "d", "e"}, m, n)); got != attendu {
			t.Errorf("%d : %s, attendu %s", n, got, attendu)
		}
	}
}
