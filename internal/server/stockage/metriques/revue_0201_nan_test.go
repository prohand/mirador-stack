// SPDX-License-Identifier: GPL-3.0-or-later

package metriques

import (
	"math"
	"testing"
	"time"

	"mirador-stack/internal/server/stockage"
)

// Un « pas de valeur » (NaN) au milieu de vraies mesures : la moyenne de la
// fenêtre est celle des vraies mesures.
func TestAgregationSansNaN(t *testing.T) {
	h := nouvelleHorloge(t0)
	m := ouvrir(t, t.TempDir(), h)
	s := serie("latence", "pc", pt(0, 2), pt(time.Minute, math.NaN()), pt(2*time.Minute, 4), pt(5*time.Minute, 1), pt(10*time.Minute, 1))
	if err := m.Ecrire(ctx, []stockage.Serie{s}); err != nil {
		t.Fatal(err)
	}
	h.regler(t0.Add(24*time.Hour + 16*time.Minute))
	if err := m.Agreger(ctx); err != nil {
		t.Fatal(err)
	}
	q, err := m.agrege.Querier(t0.UnixMilli(), t0.Add(time.Hour).UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	ss, err := lireTout(ctx, q, toutLir, nom("latence"))
	if err != nil || len(ss) != 1 || len(ss[0].Points) == 0 || ss[0].Points[0].V != 3 {
		t.Errorf("moyenne attendue 3 : %+v %v", ss, err)
	}
}
