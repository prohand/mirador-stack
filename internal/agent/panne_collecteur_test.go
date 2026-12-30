// SPDX-License-Identifier: GPL-3.0-or-later

package agent

import (
	"testing"
	"time"

	"mirador-stack/internal/agent/collect"
	"mirador-stack/internal/agent/metrics"
)

type releveTest struct {
	nom   string
	casse bool
	fois  int
}

func (r *releveTest) Nom() string { return r.nom }
func (r *releveTest) Lent() bool  { return false }

func (r *releveTest) Collecter(l *metrics.Batch) error {
	r.fois++
	l.Add("test_"+r.nom, 1)
	if r.casse {
		var vide []int
		_ = vide[r.fois]
	}
	return nil
}

// Un relevé tombe sur une erreur imprévue (SPEC § 557) : les autres mesures
// partent, lui se repose de plus en plus longtemps puis reprend.
func TestReleveEnErreur(t *testing.T) {
	a := Nouveau(cfgTest("http://127.0.0.1:1"), "t", journalMuet())
	casse, bon := &releveTest{nom: "casse", casse: true}, &releveTest{nom: "bon"}
	a.collecteurs = []collect.Collecteur{casse, bon}
	tout := func(collect.Collecteur) bool { return true }
	for i := 1; i <= 3; i++ {
		a.remplir(time.Now(), tout)
	}
	if casse.fois != 1 || bon.fois != 3 {
		t.Fatalf("casse %d fois, bon %d fois", casse.fois, bon.fois)
	}
	if a.erreurs["casse"] != 1 {
		t.Errorf("erreurs : %v", a.erreurs)
	}
	for i, attendu := range []time.Duration{5 * time.Minute, 15 * time.Minute, time.Hour, time.Hour} {
		a.repos["casse"].fin = time.Now()
		a.remplir(time.Now(), tout)
		if d := time.Until(a.repos["casse"].fin); casse.fois != i+2 || d > attendu || d < attendu-time.Minute {
			t.Errorf("essai %d : repos %v (attendu %v)", i, d, attendu)
		}
	}
	casse.casse = false
	a.repos["casse"].fin = time.Now()
	a.remplir(time.Now(), tout)
	a.remplir(time.Now(), tout)
	if casse.fois != 7 {
		t.Errorf("repris : %d", casse.fois)
	}
}
