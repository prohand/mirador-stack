// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"testing"
	"time"
)

// « Vérifier maintenant » depuis la page Alertes (SPEC § 184) : heure du
// prochain contrôle d'une règle, fin de la dernière évaluation complète,
// réveil trop rapproché repoussé (et non plus perdu).
func TestProchainControleEtReveil(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	t0 := time.Now().Truncate(time.Minute)
	if _, err := Enregistrer(ctx, db, []Regle{
		{Nom: "Docker", Expr: `x > 1`, Intervalle: Duree(15 * time.Second), Gravite: Critique, Active: true},
	}, "test", t0); err != nil {
		t.Fatal(err)
	}
	m, err := Nouveau(ctx, Options{DB: db, Donnees: tsdbTest(t), Maintenant: time.Now})
	if err != nil {
		t.Fatal(err)
	}
	p, iv := m.ProchainControle("Docker")
	if iv != 15*time.Second || p.IsZero() || p.Sub(time.Now()) > 15*time.Second {
		t.Errorf("prochain contrôle : %v (intervalle %v)", p, iv)
	}
	if p, iv := m.ProchainControle("Inconnue"); !p.IsZero() || iv != 0 {
		t.Error("règle inconnue : heure donnée")
	}
	if !m.EvalueLe().IsZero() {
		t.Error("évaluée avant toute évaluation")
	}
	m.evaluerAuReveil(ctx, time.Now())
	premiere := m.EvalueLe()
	if premiere.IsZero() {
		t.Fatal("fin d'évaluation non notée")
	}
	// Second réveil 1 s plus tard : repoussé, un réveil arrive dans le canal.
	m.evaluerAuReveil(ctx, time.Now().Add(time.Second))
	if !m.EvalueLe().Equal(premiere) {
		t.Error("réveil trop rapproché évalué tout de suite")
	}
	select {
	case <-m.reveil:
	case <-time.After(6 * time.Second):
		t.Fatal("réveil repoussé perdu")
	}
}

// Coût du compte à rebours par ligne de la page Alertes (SPEC § 184).
func BenchmarkProchainControle(b *testing.B) {
	ctx := context.Background()
	db := baseTest(b)
	if _, err := Enregistrer(ctx, db, []Regle{{Nom: "Docker", Expr: `x > 1`, Gravite: Critique, Active: true}}, "test", time.Now()); err != nil {
		b.Fatal(err)
	}
	m, err := Nouveau(ctx, Options{DB: db, Donnees: tsdbTest(b)})
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		m.ProchainControle("Docker")
	}
}
