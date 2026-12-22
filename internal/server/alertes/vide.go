// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"time"

	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql/parser"
	"github.com/prometheus/prometheus/storage"
	"github.com/prometheus/prometheus/tsdb/chunkenc"
)

// Pourquoi un graphique est vide (SPEC § 284) : la mesure arrive-t-elle, et
// sinon, est-elle déjà arrivée, ou d'ailleurs ?
//
// Coût : rien pour un graphique qui a des données. Pour un vide, quelques
// lectures d'index, et une seule valeur par série trouvée ; jamais les
// valeurs de toute la période.

// CauseVide : ce qu'on sait dire d'un résultat vide.
type CauseVide int

// Causes, dans l'ordre où elles sont cherchées.
const (
	VideInconnu  CauseVide = iota // lecture en erreur, expression sans mesure
	VideFiltre                    // les mesures arrivent, aucune ne remplit la condition
	VideAncien                    // reçue avant la période (Derniere)
	VideAilleurs                  // reçue, mais pas de cette machine ou de ce filtre
	VideJamais                    // jamais reçue
)

// Vide : cause, et la première mesure qui manque.
type Vide struct {
	Cause    CauseVide
	Mesure   string    // nom de la mesure ('' : choisie par motif)
	Machine  string    // machine demandée, s'il n'y en a qu'une
	SNMP     bool      // mesure relevée en SNMP (job="snmp")
	Derniere time.Time // VideAncien : dernière valeur, à 1 min près
}

const (
	videRecul     = 30 * 24 * time.Hour // recherche d'une valeur plus ancienne
	videPrecision = time.Minute
	videSeriesMax = 200 // séries ouvertes au plus par recherche
)

// PourquoiVide : pourquoi expr ne donne rien sur [debut, fin].
func (l *Lecteur) PourquoiVide(ctx context.Context, expr string, debut, fin time.Time) Vide {
	e, err := AnalyserExpr(expr)
	if err != nil {
		return Vide{}
	}
	if err := l.prendre(ctx); err != nil {
		return Vide{}
	}
	defer func() { <-l.jetons }()
	ctx, stop := context.WithTimeout(ctx, lecteurDelai)
	defer stop()

	var manque *parser.VectorSelector
	mesures, machine := false, ""
	voit, err := peutVoir(e, func(vs *parser.VectorSelector) (bool, error) {
		mesures = true
		for _, f := range vs.LabelMatchers {
			if f.Name == "instance" && f.Type == labels.MatchEqual {
				machine = f.Value
			}
			// Absente quand tout va bien : son absence ne dit rien.
			if f.Name == model.MetricNameLabel && f.Type == labels.MatchEqual && mesuresIntermittentes[f.Value] {
				return true, nil
			}
		}
		ok, err := l.recue(ctx, vs.LabelMatchers, debut.Add(-vs.OriginalOffset), fin.Add(-vs.OriginalOffset))
		if !ok && manque == nil {
			manque = vs
		}
		return ok, err
	})
	if err != nil || !mesures {
		return Vide{}
	}
	if voit || manque == nil {
		return Vide{Cause: VideFiltre, Machine: machine}
	}

	v := Vide{Cause: VideJamais, Machine: machine}
	var nom []*labels.Matcher
	for _, f := range manque.LabelMatchers {
		egal := f.Type == labels.MatchEqual
		switch f.Name {
		case model.MetricNameLabel:
			nom = append(nom, f)
			if egal {
				v.Mesure = f.Value
			}
		case "job":
			if egal && f.Value == "snmp" {
				v.SNMP = true
				nom = append(nom, f)
			}
		}
	}
	// Plus ancienne que la période ? La plus grande date d'où l'on voit
	// encore une valeur, par moitiés (une dizaine de lectures).
	avant := debut.Add(-videRecul)
	if ok, err := l.recue(ctx, manque.LabelMatchers, avant, debut); err != nil {
		return Vide{}
	} else if ok {
		haut := debut
		for haut.Sub(avant) > videPrecision {
			milieu := avant.Add(haut.Sub(avant) / 2)
			ok, err := l.recue(ctx, manque.LabelMatchers, milieu, debut)
			if err != nil {
				return Vide{}
			}
			if ok {
				avant = milieu
			} else {
				haut = milieu
			}
		}
		v.Cause, v.Derniere = VideAncien, avant
		return v
	}
	if len(nom) > 0 && len(manque.LabelMatchers) > len(nom) {
		if ok, err := l.recue(ctx, nom, debut, fin); err != nil {
			return Vide{}
		} else if ok {
			v.Cause = VideAilleurs
		}
	}
	return v
}

// recue : au moins une valeur de ces séries dans [debut, fin] ? S'arrête à
// la première trouvée.
func (l *Lecteur) recue(ctx context.Context, filtres []*labels.Matcher, debut, fin time.Time) (bool, error) {
	mint, maxt := debut.UnixMilli(), fin.UnixMilli()
	q, err := l.donnees.Querier(mint, maxt)
	if err != nil {
		return false, err
	}
	defer q.Close()
	set := q.Select(ctx, false, &storage.SelectHints{Start: mint, End: maxt}, filtres...)
	var it chunkenc.Iterator
	for n := 0; set.Next(); n++ {
		if n >= videSeriesMax {
			return true, nil // autant de séries : la mesure arrive
		}
		it = set.At().Iterator(it)
		if it.Next() != chunkenc.ValNone {
			return true, nil
		}
		if err := it.Err(); err != nil {
			return false, err
		}
	}
	return false, set.Err()
}
