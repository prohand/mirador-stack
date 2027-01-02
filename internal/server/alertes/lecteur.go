// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql"
	"github.com/prometheus/prometheus/promql/parser"
	"github.com/prometheus/prometheus/storage"
)

// Lecteur : requêtes PromQL pour l'interface (graphiques, tableaux, « tester
// la règle »). Même langage restreint que les règles (liste blanche de
// fonctions, pas de « @ »), et ses propres limites : au plus 2 requêtes en
// même temps, 500 000 points chargés, 10 s, 2 000 séries et 1 500 pas par
// courbe. Une page lourde ne peut donc ni saturer la mémoire ni ralentir les
// alertes.
type Lecteur struct {
	moteur  *promql.Engine
	compte  *promql.Engine // courbes avec count_values : bien moins de points
	donnees storage.Queryable
	jetons  chan struct{}
	mu      sync.Mutex
	comptes map[int64]chan struct{} // places de chaque compte vu
}

// Limites du lecteur.
const (
	LecteurPointsMax = 500_000
	LecteurSeriesMax = 2000
	LecteurPasMax    = 1500
	lecteurDelai     = 10 * time.Second
	// Courbe avec count_values : une série par valeur, donc beaucoup de séries
	// presque vides, chacune avec la place de tous ses pas (SPEC § 312).
	lecteurComptePoints = 20_000
	lecteurComptePas    = 100
	// Lectures en même temps : 3 en tout, 2 par compte (SPEC § 317). Un
	// compte seul en a donc 2, comme avant, et n'empêche pas les autres.
	lecteurPlaces       = 3
	lecteurPlacesCompte = 2
	lecteurAttente      = 5 * time.Second
)

type cleCompte struct{}

// PourCompte : contexte d'une requête faite pour ce compte de l'interface.
func PourCompte(ctx context.Context, compte int64) context.Context {
	return context.WithValue(ctx, cleCompte{}, compte)
}

// CompteDe : compte de la requête (0 : tâche du serveur).
func CompteDe(ctx context.Context) int64 {
	id, _ := ctx.Value(cleCompte{}).(int64)
	return id
}

// moteursCommuns : un moteur PromQL par nombre de points permis, partagé par
// tous les lecteurs (SPEC § 523). Chaque moteur garde environ 0,4 Mo de
// statistiques internes que personne ne lit, et le serveur a une douzaine de
// lecteurs. Un moteur ne garde rien d'une requête à l'autre : les places et
// les données restent propres à chaque lecteur.
var moteursCommuns struct {
	mu sync.Mutex
	m  map[int]*promql.Engine
}

func moteurCommun(points int, journal *slog.Logger) *promql.Engine {
	moteursCommuns.mu.Lock()
	defer moteursCommuns.mu.Unlock()
	if e := moteursCommuns.m[points]; e != nil {
		return e
	}
	e := promql.NewEngine(promql.EngineOpts{
		Logger:        journal.With("composant", "promql-interface"),
		MaxSamples:    points,
		Timeout:       lecteurDelai,
		LookbackDelta: 5 * time.Minute,
		Parser:        analyseur,
	})
	if moteursCommuns.m == nil {
		moteursCommuns.m = map[int]*promql.Engine{}
	}
	moteursCommuns.m[points] = e
	return e
}

// NouveauLecteur : donnees choisit la base (brute ou agrégée) selon la période.
func NouveauLecteur(donnees storage.Queryable, journal *slog.Logger) *Lecteur {
	if journal == nil {
		journal = slog.New(slog.DiscardHandler)
	}
	return &Lecteur{
		donnees: donnees,
		jetons:  make(chan struct{}, lecteurPlaces),
		comptes: map[int64]chan struct{}{},
		moteur:  moteurCommun(LecteurPointsMax, journal),
		compte:  moteurCommun(lecteurComptePoints, journal),
	}
}

// Echantillon : une valeur d'une série à un instant.
type Echantillon struct {
	Etiquettes labels.Labels
	Valeur     float64
}

// Courbe : une série sur une période (horodatages en millisecondes).
type Courbe struct {
	Etiquettes labels.Labels
	T          []int64
	V          []float64
}

// ErrOccupe : trop de requêtes en même temps.
var ErrOccupe = errors.New("serveur occupé : réessayer dans un instant")

// prendre : une place de lecture ; d'abord parmi celles du compte, puis
// parmi celles de tous. liberer est à appeler à la fin.
func (l *Lecteur) prendre(ctx context.Context) (liberer func(), err error) {
	fin := time.NewTimer(lecteurAttente)
	defer fin.Stop()
	entrer := func(places chan struct{}) error {
		select {
		case places <- struct{}{}:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case <-fin.C:
			return ErrOccupe
		}
	}
	id := CompteDe(ctx)
	if id == 0 {
		if err := entrer(l.jetons); err != nil {
			return nil, err
		}
		return func() { <-l.jetons }, nil
	}
	l.mu.Lock()
	siennes := l.comptes[id]
	if siennes == nil {
		siennes = make(chan struct{}, lecteurPlacesCompte)
		l.comptes[id] = siennes
	}
	l.mu.Unlock()
	if err := entrer(siennes); err != nil {
		return nil, err
	}
	if err := entrer(l.jetons); err != nil {
		<-siennes
		return nil, err
	}
	return func() { <-l.jetons; <-siennes }, nil
}

// Instant : valeur de l'expression à l'instant t.
func (l *Lecteur) Instant(ctx context.Context, expr string, t time.Time) ([]Echantillon, error) {
	return l.instant(ctx, expr, t, LecteurSeriesMax)
}

// InstantParc : comme Instant, sans la limite de 2 000 séries. Pour lire une
// mesure de tout le parc : une seule machine a droit à 2 000 séries par nom,
// et faisait donc échouer la lecture pour toutes les autres. Seulement avec
// une expression écrite dans le code, jamais saisie. Restent les quotas de
// séries à la réception, et les 500 000 points et 10 s du moteur.
func (l *Lecteur) InstantParc(ctx context.Context, expr string, t time.Time) ([]Echantillon, error) {
	return l.instant(ctx, expr, t, 0)
}

// instant : seriesMax à 0 = pas de limite de séries.
func (l *Lecteur) instant(ctx context.Context, expr string, t time.Time, seriesMax int) ([]Echantillon, error) {
	if _, err := AnalyserExpr(expr); err != nil {
		return nil, err
	}
	liberer, err := l.prendre(ctx)
	if err != nil {
		return nil, err
	}
	defer liberer()
	q, err := l.moteur.NewInstantQuery(ctx, l.donnees, nil, expr, t)
	if err != nil {
		return nil, err
	}
	defer q.Close()
	res := q.Exec(ctx)
	if res.Err != nil {
		return nil, res.Err
	}
	switch v := res.Value.(type) {
	case promql.Vector:
		if seriesMax > 0 && len(v) > seriesMax {
			return nil, fmt.Errorf("trop de séries (%d, %d au plus) : affiner", len(v), seriesMax)
		}
		out := make([]Echantillon, 0, len(v))
		for _, s := range v {
			if s.H == nil {
				out = append(out, Echantillon{Etiquettes: s.Metric, Valeur: s.F})
			}
		}
		return out, nil
	case promql.Scalar:
		return []Echantillon{{Etiquettes: labels.EmptyLabels(), Valeur: v.V}}, nil
	}
	return nil, fmt.Errorf("résultat de type %s inattendu", res.Value.Type())
}

// Series : étiquettes des séries du sélecteur qui ont des points sur [debut,
// fin]. Les points ne sont pas lus : bien moins cher que last_over_time quand
// seule la liste compte (SPEC § 618). Précis au morceau de stockage près (deux
// heures environ).
func (l *Lecteur) Series(ctx context.Context, selecteur string, debut, fin time.Time) ([]labels.Labels, error) {
	e, err := AnalyserExpr(selecteur)
	if err != nil {
		return nil, err
	}
	vs, ok := e.(*parser.VectorSelector)
	if !ok {
		return nil, errors.New("liste de séries : sélecteur simple attendu")
	}
	liberer, err := l.prendre(ctx)
	if err != nil {
		return nil, err
	}
	defer liberer()
	q, err := l.donnees.Querier(debut.UnixMilli(), fin.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer q.Close()
	set := q.Select(ctx, false, &storage.SelectHints{Start: debut.UnixMilli(), End: fin.UnixMilli(), Func: "series"}, vs.LabelMatchers...)
	var out []labels.Labels
	for set.Next() {
		out = append(out, set.At().Labels())
	}
	return out, set.Err()
}

// Plage : courbes de l'expression sur [debut, fin], un point par pas. Le
// pas est agrandi si la période demande plus de 1 500 points par courbe.
func (l *Lecteur) Plage(ctx context.Context, expr string, debut, fin time.Time, pas time.Duration) ([]Courbe, time.Duration, error) {
	return l.plage(ctx, expr, debut, fin, pas, LecteurSeriesMax)
}

// PlageParc : comme Plage, sans la limite de 2 000 séries (SPEC § 625) : un
// gros parc a plus de 2 000 conteneurs, et n'avait alors plus aucune courbe.
// Mêmes conditions qu'InstantParc : une expression écrite dans le code,
// jamais saisie ; restent les 500 000 points et les 10 s du moteur.
func (l *Lecteur) PlageParc(ctx context.Context, expr string, debut, fin time.Time, pas time.Duration) ([]Courbe, time.Duration, error) {
	return l.plage(ctx, expr, debut, fin, pas, 0)
}

// plage : seriesMax à 0 = pas de limite de séries.
func (l *Lecteur) plage(ctx context.Context, expr string, debut, fin time.Time, pas time.Duration, seriesMax int) ([]Courbe, time.Duration, error) {
	e, err := AnalyserExpr(expr)
	if err != nil {
		return nil, 0, err
	}
	moteur, pasMax := l.moteur, time.Duration(LecteurPasMax)
	if compteValeurs(e) {
		moteur, pasMax = l.compte, lecteurComptePas
	}
	if !fin.After(debut) || fin.Sub(debut) > 31*24*time.Hour {
		return nil, 0, errors.New("période invalide (31 jours au plus)")
	}
	if min := fin.Sub(debut) / pasMax; pas < min {
		pas = min
	}
	if pas < 10*time.Second {
		pas = 10 * time.Second
	}
	pas = pas.Truncate(time.Second)
	liberer, err := l.prendre(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer liberer()
	q, err := moteur.NewRangeQuery(ctx, l.donnees, nil, expr, debut, fin, pas)
	if err != nil {
		return nil, 0, err
	}
	defer q.Close()
	res := q.Exec(ctx)
	if res.Err != nil {
		return nil, 0, res.Err
	}
	m, ok := res.Value.(promql.Matrix)
	if !ok {
		return nil, 0, fmt.Errorf("résultat de type %s inattendu", res.Value.Type())
	}
	if seriesMax > 0 && len(m) > seriesMax {
		return nil, 0, fmt.Errorf("trop de séries (%d, %d au plus) : affiner", len(m), seriesMax)
	}
	out := make([]Courbe, 0, len(m))
	for _, s := range m {
		c := Courbe{Etiquettes: s.Metric, T: make([]int64, len(s.Floats)), V: make([]float64, len(s.Floats))}
		for i, p := range s.Floats {
			c.T[i], c.V[i] = p.T, p.F
		}
		out = append(out, c)
	}
	return out, pas, nil
}

// Parc : lecteur des suivis de fond (failles, paquets, adresses IP,
// changements). Leurs expressions sont écrites dans le code et couvrent tout
// le parc : sans la limite de 2 000 séries, qu'une seule machine pouvait
// remplir, ce qui arrêtait le suivi de toutes les autres (SPEC § 318).
type Parc struct{ L *Lecteur }

// Instant : voir InstantParc.
func (p Parc) Instant(ctx context.Context, expr string, t time.Time) ([]Echantillon, error) {
	return p.L.InstantParc(ctx, expr, t)
}

// ParMachine : max valeurs gardées au plus par machine (étiquette instance).
func ParMachine(ech []Echantillon, max int) []Echantillon {
	nb := map[string]int{}
	out := ech[:0]
	for _, e := range ech {
		m := e.Etiquettes.Get("instance")
		if nb[m]++; nb[m] <= max {
			out = append(out, e)
		}
	}
	return out
}
