// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// Serveur démarré avec deux heures d'avance, puis remis à l'heure : les règles
// reprennent tout de suite, et la grâce du démarrage ne dure pas deux heures
// de plus (SPEC § 625).
func TestHorlogeReculee(t *testing.T) {
	ctx, db, ts := t.Context(), baseTest(t), tsdbTest(t)
	vrai := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	h := vrai.Add(2 * time.Hour)
	if _, err := Enregistrer(ctx, db, []Regle{{Nom: "Up", Expr: "up == 0", Gravite: Critique, Intervalle: Duree(30 * time.Second), Active: true, Resume: "x", Groupe: "g"}}, "test", h); err != nil {
		t.Fatal(err)
	}
	m, err := Nouveau(ctx, Options{DB: db, Donnees: ts, Maintenant: func() time.Time { return h }, Grace: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	ecrirePoints(t, ts, labels.FromStrings("__name__", "up", "instance", "srv"), vrai, vrai.Add(time.Hour), 30*time.Second, func(time.Time) float64 { return 0 })
	m.EvaluerDues(ctx, h)
	h = h.Add(30 * time.Second)
	m.EvaluerDues(ctx, h)
	avant := m.Sante()[0].Evaluations
	if m.heureReculee(h) {
		t.Error("horloge dite reculée alors qu'elle avance normalement")
	}

	h = vrai.Add(time.Minute)
	if !m.heureReculee(h) {
		t.Fatal("recul de l'horloge pas vu")
	}
	m.EvaluerDues(ctx, h)
	if n := m.Sante()[0].Evaluations; n != avant+1 {
		t.Fatalf("%d évaluations, %d attendues : la règle attend encore l'heure d'avant", n, avant+1)
	}
	if m.heureReculee(h) {
		t.Error("échéance pas recalculée")
	}
	for range 3 { // la grâce (1 min) finit normalement
		h = h.Add(30 * time.Second)
		m.EvaluerDues(ctx, h)
	}
	if l := m.EnCours(); len(l) != 1 || l[0].Etat != Active {
		t.Errorf("alerte pas active après la grâce : %+v", l)
	}
}

// Rien de nouveau à poser : aucune écriture, le serveur démarre même quand la
// base ne peut plus rien écrire (disque plein, SPEC § 625).
func TestPoserDefautsSansEcrire(t *testing.T) {
	ctx, db := t.Context(), baseTest(t)
	if n, err := PoserDefauts(ctx, db, time.Now()); err != nil || n == 0 {
		t.Fatal(n, err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA query_only = 1`); err != nil {
		t.Fatal(err)
	}
	if n, err := PoserDefauts(ctx, db, time.Now()); err != nil || n != 0 {
		t.Errorf("second démarrage : %d règles, %v", n, err)
	}
}
