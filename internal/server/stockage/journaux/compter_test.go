// SPDX-License-Identifier: GPL-3.0-or-later

package journaux

import (
	"context"
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"mirador-stack/internal/server/stockage"
)

func classeTest(n string) int {
	switch n {
	case "err":
		return 2
	case "warning":
		return 1
	}
	return 0
}

// Compter donne les mêmes nombres que Chercher, avec les mêmes filtres.
func TestCompterCommeChercher(t *testing.T) {
	h := nouvelleHorloge(t0)
	m, err := Ouvrir(Options{Dossier: t.TempDir(), Maintenant: h.maintenant, TailleBloc: 4 << 10})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Fermer()
	r := rand.New(rand.NewPCG(3, 4)) // #nosec G404 -- données de test
	for i := range 3000 {
		h.regler(t0.Add(time.Duration(i) * time.Second))
		l := stockage.Ligne{T: t0.Add(time.Duration(i) * time.Second).UnixMilli(), Msg: fmt.Sprintf("Requête %d Échec=%d", i, r.IntN(5)),
			Champs: map[string]string{"host": fmt.Sprintf("m%d", r.IntN(4))}}
		if n := []string{"err", "warning", "info", ""}[r.IntN(4)]; n != "" {
			l.Champs["level"] = n
		}
		if err := m.Ecrire(ctx, []stockage.Ligne{l}); err != nil {
			t.Fatal(err)
		}
	}
	if m.Blocs.Load() < 5 {
		t.Fatalf("%d blocs : trop peu pour le test", m.Blocs.Load())
	}
	debut, fin := t0.Add(100*time.Second).UnixMilli(), t0.Add(2999*time.Second).UnixMilli()
	const nb = 7
	for i, x := range []Requete{
		{}, {Champs: map[string]string{"host": "m1"}}, {Champs: map[string]string{"host": "m1"}, Variantes: map[string][]string{"host": {"m2"}}},
		{Exclus: map[string][]string{"level": {"err"}}}, {Mots: "échec"}, {Contient: "échec=3"}, {Champs: map[string]string{"host": "absente"}},
		{Depuis: map[string]int64{"m0": t0.Add(2000 * time.Second).UnixMilli()}},
	} {
		x.Debut, x.Fin, x.Limite = debut, fin, 10_000
		res, err := m.Chercher(ctx, x, LimitesRechercheDefaut())
		if err != nil || res.Tronque {
			t.Fatalf("cas %d : %v, tronqué %v", i, err, res.Tronque)
		}
		var attendu [nb][3]int
		for _, l := range res.Lignes {
			k := min(int(float64(l.T-debut)/(float64(fin-debut)/nb)), nb-1)
			attendu[k][classeTest(l.Champs["level"])]++
		}
		c, err := m.Compter(ctx, x, LimitesRechercheDefaut(), nb, classeTest)
		if err != nil || !c.Complet || c.Depuis != debut || [nb][3]int(c.Tranches) != attendu {
			t.Errorf("cas %d : %v %+v, %v attendu", i, err, c, attendu)
		}
	}
}

// Coupé en route : les tranches récentes sont complètes à partir de Depuis.
func TestCompterCoupe(t *testing.T) {
	h := nouvelleHorloge(t0)
	m, err := Ouvrir(Options{Dossier: t.TempDir(), Maintenant: h.maintenant, TailleBloc: 4 << 10})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Fermer()
	for i := range 2000 {
		h.regler(t0.Add(time.Duration(i) * time.Second))
		_ = m.Ecrire(ctx, []stockage.Ligne{{T: t0.Add(time.Duration(i) * time.Second).UnixMilli(), Msg: "une ligne de journal", Champs: map[string]string{"host": "a"}}})
	}
	x := Requete{Debut: t0.UnixMilli(), Fin: t0.Add(2000 * time.Second).UnixMilli(), Limite: 10_000}
	lim := LimitesRechercheDefaut()
	lim.MaxBlocs = 2
	c, err := m.Compter(ctx, x, lim, 10, classeTest)
	if err != nil || c.Complet || c.Depuis <= x.Debut || c.Depuis > x.Fin {
		t.Fatalf("%v %+v", err, c)
	}
	n := 0
	for _, y := range c.Tranches {
		n += y[0]
	}
	x.Debut = c.Depuis
	if res, _ := m.Chercher(ctx, x, LimitesRechercheDefaut()); n != len(res.Lignes) {
		t.Errorf("%d lignes comptées depuis Depuis, %d attendues", n, len(res.Lignes))
	}
	fini, stop := context.WithCancel(ctx)
	stop()
	if c, _ = m.Compter(fini, x, LimitesRechercheDefaut(), 10, classeTest); c.Complet {
		t.Error("page quittée : compte annoncé complet")
	}
	if _, err = m.Compter(ctx, Requete{Debut: 2, Fin: 1}, LimitesRechercheDefaut(), 10, classeTest); err == nil {
		t.Error("bornes inversées acceptées")
	}
}

// SPEC § 469 : Regarde ne dit vrai que si une page de logs en direct attend.
func TestRegarde(t *testing.T) {
	m, err := Ouvrir(Options{Dossier: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Fermer() }()
	if m.Regarde() {
		t.Error("personne ne regarde")
	}
	if m.Arrivees(); !m.Regarde() {
		t.Error("page ouverte pas vue")
	}
	if m.regardeLe.Add(-int64(time.Minute)); m.Regarde() {
		t.Error("page fermée depuis une minute")
	}
}
