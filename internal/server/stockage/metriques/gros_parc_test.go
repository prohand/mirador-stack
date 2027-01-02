// SPDX-License-Identifier: GPL-3.0-or-later

package metriques

import (
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/prometheus/prometheus/storage"
	"github.com/prometheus/prometheus/tsdb/chunkenc"

	"mirador-stack/internal/server/stockage"
)

func TestBlocMax(t *testing.T) {
	const jour = 24 * time.Hour
	for garde, veut := range map[time.Duration]time.Duration{2 * jour: 6 * time.Hour, 7 * jour: 16*time.Hour + 48*time.Minute, 30 * jour: 3 * jour, 3650 * jour: 31 * jour} {
		if v := blocMax(garde); v != veut {
			t.Errorf("%v : %v, attendu %v", garde, v, veut)
		}
	}
}

// SPEC § 618 : les blocs de 2 h sont regroupés, sans perdre ni changer un
// point, et rien n'est effacé avant la fin de la conservation.
func TestBlocsRegroupes(t *testing.T) {
	h := nouvelleHorloge(t0)
	m := ouvrir(t, t.TempDir(), h)
	defer m.Fermer()
	const heures = 60
	for i := range heures * 12 {
		d := time.Duration(i) * 5 * time.Minute
		h.regler(t0.Add(d))
		if err := m.Ecrire(ctx, []stockage.Serie{serie("node_load1", "pc", pt(d, float64(i))), serie("node_load1", "nas", pt(d, -float64(i)))}); err != nil {
			t.Fatal(err)
		}
		if i%24 == 0 {
			if err := m.brut.Compact(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := m.brut.Compact(ctx); err != nil {
		t.Fatal(err)
	}
	blocs := m.brut.Blocks()
	long := int64(0)
	for _, b := range blocs {
		long = max(long, b.Meta().MaxTime-b.Meta().MinTime)
	}
	if len(blocs) > heures/6+4 || long != (6*time.Hour).Milliseconds() {
		t.Errorf("%d blocs, le plus long de %v", len(blocs), time.Duration(long)*time.Millisecond)
	}
	ss, err := m.Lire(ctx, t0.UnixMilli(), h.maintenant().UnixMilli(), toutLir, nom("node_load1"))
	if err != nil || len(ss) != 2 {
		t.Fatal(len(ss), err)
	}
	for _, s := range ss {
		if len(s.Points) != heures*12 {
			t.Fatalf("%d points", len(s.Points))
		}
		for i, p := range s.Points {
			if p.T != t0.Add(time.Duration(i)*5*time.Minute).UnixMilli() || p.V != float64(i) && p.V != -float64(i) {
				t.Fatalf("point %d : %+v", i, p)
			}
		}
	}
}

// SPEC § 618 : avancer pas à pas ou sauter donne les mêmes points.
func TestLecturePasAPas(t *testing.T) {
	h := nouvelleHorloge(t0)
	m := ouvrir(t, t.TempDir(), h)
	defer m.Fermer()
	r := rand.New(rand.NewPCG(1, 2))
	fin := time.Duration(0)
	for i := range 3000 { // points irréguliers, avec des trous de plusieurs heures
		fin += time.Duration(1+r.IntN(120)) * time.Second
		if r.IntN(300) == 0 {
			fin += time.Duration(r.IntN(8)) * time.Hour
		}
		h.regler(t0.Add(fin))
		ss := []stockage.Serie{serie("node_load1", "pc", pt(fin, float64(i)))}
		if i%7 == 0 {
			ss = append(ss, serie("node_load1", "nas", pt(fin, float64(i))))
		}
		if err := m.Ecrire(ctx, ss); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.brut.Compact(ctx); err != nil {
		t.Fatal(err)
	}
	a, z := t0.UnixMilli(), t0.Add(fin).UnixMilli()
	// suite : points rencontrés pour une même liste d'avances et de sauts,
	// avec l'itérateur d'une série réutilisé pour la suivante.
	suite := func(ouvrir func() (storage.Querier, error), graine uint64) (out []string) {
		q, err := ouvrir()
		if err != nil {
			t.Fatal(err)
		}
		defer q.Close()
		r := rand.New(rand.NewPCG(graine, 3))
		set := q.Select(ctx, true, nil, nom("node_load1"))
		var it chunkenc.Iterator
		for set.Next() {
			it = set.At().Iterator(it)
			out = append(out, set.At().Labels().String())
			for cible := a; ; {
				var v chunkenc.ValueType
				if r.IntN(3) == 0 {
					v = it.Next()
				} else {
					cible += []int64{0, 1000, 60_000, 1_800_000, 40_000_000}[r.IntN(5)]
					v = it.Seek(cible)
				}
				if v == chunkenc.ValNone {
					break
				}
				ts, x := it.At()
				cible = max(cible, ts)
				out = append(out, fmt.Sprint(ts, x))
			}
			if it.Err() != nil {
				t.Fatal(it.Err())
			}
		}
		return out
	}
	for graine := range uint64(60) {
		veut := suite(func() (storage.Querier, error) { q, _, err := m.choisirBase(a, z); return q, err }, graine)
		lu := suite(func() (storage.Querier, error) { q, _, err := m.Interroger(a, z); return q, err }, graine)
		if len(veut) < 4 || fmt.Sprint(veut) != fmt.Sprint(lu) {
			t.Fatalf("graine %d : %d et %d points, différents", graine, len(veut), len(lu))
		}
	}
}
