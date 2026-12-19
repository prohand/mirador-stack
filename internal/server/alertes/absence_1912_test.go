// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// Revue du 19/12, SPEC § 245 : option « Ouvrir ».
//   - les filtres de la règle sont gardés : une machine qui n'a que des
//     séries écartées par la règle n'a pas d'alerte « données absentes » ;
//   - un nom donné par une expression régulière est trouvé ;
//   - si la requête annexe échoue (limite de points), la règle est quand
//     même évaluée : ses alertes s'ouvrent, l'erreur est dans sa santé.
func TestOuvrirFiltresEtErreur(t *testing.T) {
	ctx := context.Background()
	t0 := time.Now().Truncate(time.Minute).Add(-6 * time.Hour)
	silence := t0.Add(time.Hour)
	donnees := tsdbTest(t)
	fs := func(m, typ string) labels.Labels {
		return labels.FromStrings("__name__", "node_filesystem_avail_bytes", "instance", m, "fstype", typ)
	}
	charge := func(m string) labels.Labels { return labels.FromStrings("__name__", "node_load5", "instance", m) }
	app := donnees.Appender(ctx)
	for ts := t0; ts.Before(t0.Add(3 * time.Hour)); ts = ts.Add(30 * time.Second) {
		if !ts.After(silence) {
			_, _ = app.Append(0, fs("x", "ext4"), ts.UnixMilli(), 100)
			_, _ = app.Append(0, fs("y", "tmpfs"), ts.UnixMilli(), 100)
			_, _ = app.Append(0, charge("z"), ts.UnixMilli(), 0)
		}
		_, _ = app.Append(0, charge("vivant"), ts.UnixMilli(), 5)
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	dernieres := map[string]time.Time{"x": silence, "y": silence, "z": silence, "vivant": t0.Add(3 * time.Hour)}
	essai := func(t *testing.T, expr string, maxPoints int) (*Moteur, func(time.Time) []Evenement) {
		db := baseTest(t)
		r := Regle{Nom: "Essai", Groupe: "hote", Intervalle: Duree(time.Minute), Expr: expr,
			Gravite: Critique, Active: true, Absence: AbsenceOuvrir}
		if _, err := Enregistrer(ctx, db, []Regle{r}, "test", t0); err != nil {
			t.Fatal(err)
		}
		m, err := Nouveau(ctx, Options{DB: db, Donnees: donnees, MaxPoints: maxPoints, Maintenant: func() time.Time { return t0.Add(-time.Hour) },
			DerniereDonnee: func(i string) (time.Time, bool) { d, ok := dernieres[i]; return d, ok }})
		if err != nil {
			t.Fatal(err)
		}
		return m, func(ts time.Time) []Evenement { return m.EvaluerTout(ctx, ts) }
	}
	machines := func(evs []Evenement) string {
		var n []string
		for _, e := range evs {
			n = append(n, e.Type+":"+e.Alerte.Machine())
		}
		return strings.Join(n, ",")
	}

	t.Run("filtres gardés", func(t *testing.T) {
		_, eval := essai(t, `node_filesystem_avail_bytes{fstype="ext4"} < 10`, 0)
		if got := machines(eval(silence.Add(12 * time.Minute))); got != "debut:x" {
			t.Fatalf("%q, attendu debut:x (y n'a que du tmpfs)", got)
		}
	})
	t.Run("expression régulière", func(t *testing.T) {
		_, eval := essai(t, `{__name__=~"node_load(1|5)"} > 1`, 0)
		eval(silence.Add(time.Minute)) // « vivant » en attente puis en alerte
		if got := machines(eval(silence.Add(12 * time.Minute))); !strings.Contains(got, "debut:z") {
			t.Fatalf("%q : z muette sans alerte", got)
		}
	})
	t.Run("requête annexe en échec", func(t *testing.T) {
		// 80 points par série sur 40 min : au-delà de 60 ; la requête
		// principale (instantanée) passe.
		m, eval := essai(t, `{__name__=~"node_load(1|5)"} > 1`, 60)
		if got := machines(eval(silence.Add(time.Minute))); got != "debut:vivant" {
			t.Fatalf("%q : la règle doit être évaluée malgré l'échec", got)
		}
		s := m.Sante()
		if len(s) != 1 || !strings.Contains(s[0].Erreur, "machines ayant des données") || s[0].Erreurs == 0 {
			t.Fatalf("santé : %+v", s)
		}
	})
}
