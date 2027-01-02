// SPDX-License-Identifier: GPL-3.0-or-later

package metriques

import (
	"context"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/storage"
	"github.com/prometheus/prometheus/tsdb/chunkenc"
)

// Lecture pas à pas (SPEC § 618).
//
// Une période de 30 jours est rangée dans des dizaines de blocs. Pour sauter
// à une heure donnée (Seek), la bibliothèque repositionne les lecteurs de
// tous les blocs et refait leur classement. Une courbe de 30 jours saute
// 1 440 fois par série : presque tout le temps de la page partait là. Quand le
// point cherché est proche, avancer point par point (Next) donne exactement le
// même résultat, sans toucher aux autres blocs.

// pasMax : au-delà de ce nombre de points à passer, un saut coûte moins cher.
const pasMax = 256

type querierPasAPas struct{ storage.Querier }

func (q querierPasAPas) Select(ctx context.Context, tri bool, h *storage.SelectHints, f ...*labels.Matcher) storage.SeriesSet {
	return &seriesPasAPas{SeriesSet: q.Querier.Select(ctx, tri, h, f...)}
}

type seriesPasAPas struct{ storage.SeriesSet }

func (s *seriesPasAPas) At() storage.Series { return seriePasAPas{s.SeriesSet.At()} }

type seriePasAPas struct{ storage.Series }

func (s seriePasAPas) Iterator(it chunkenc.Iterator) chunkenc.Iterator {
	p, ok := it.(*iterateurPasAPas[int64])
	if !ok {
		return &iterateurPasAPas[int64]{Iterator: s.Series.Iterator(it)}
	}
	*p = iterateurPasAPas[int64]{Iterator: s.Series.Iterator(p.Iterator)}
	return p
}

// iterateurPasAPas : typ et t sont le point où il se trouve (ValNone : pas
// encore parti, ou fini) ; ecart, l'écart entre ses deux derniers points.
// T vaut toujours int64 : « go vet » prend sinon Seek pour celui des fichiers
// (io.Seeker), qui a d'autres paramètres.
type iterateurPasAPas[T ~int64] struct {
	chunkenc.Iterator
	typ      chunkenc.ValueType
	t, ecart int64
}

func (i *iterateurPasAPas[T]) noter(v chunkenc.ValueType) chunkenc.ValueType {
	if i.typ = v; v != chunkenc.ValNone {
		i.t = i.AtT()
	}
	return v
}

func (i *iterateurPasAPas[T]) Next() chunkenc.ValueType {
	avant, suivait := i.t, i.typ != chunkenc.ValNone
	v := i.noter(i.Iterator.Next())
	if v != chunkenc.ValNone && suivait {
		i.ecart = i.t - avant
	}
	return v
}

func (i *iterateurPasAPas[T]) Seek(cible T) chunkenc.ValueType {
	t := int64(cible)
	if i.typ == chunkenc.ValNone {
		return i.noter(i.Iterator.Seek(t))
	}
	for n := 0; i.t < t; n++ {
		if n >= pasMax || t-i.t > pasMax*max(i.ecart, 1000) {
			return i.noter(i.Iterator.Seek(t))
		}
		if i.Next() == chunkenc.ValNone {
			break
		}
	}
	return i.typ
}
