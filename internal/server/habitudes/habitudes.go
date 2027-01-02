// SPDX-License-Identifier: GPL-3.0-or-later

// Package habitudes : « inhabituel pour cette heure-ci » (SPEC § 190, idée
// des « anomaly monitors » de Datadog et New Relic : idée seulement, aucun
// code).
//
// Pour quelques mesures par machine (CPU, mémoire, réseau, disque), on
// apprend ce qui est habituel à chaque heure de la journée, d'après les 14
// derniers jours : une sauvegarde qui charge le disque chaque nuit à 2 h
// est normale à 2 h, pas à 15 h. Puis, toutes les 5 minutes, la moyenne des
// 15 dernières minutes est comparée à l'habitude de l'heure en cours.
//
// Coût : l'habitude est recalculée une fois par jour (une requête par mesure
// et par paquet de 20 machines, sur 14 jours au pas d'une heure) et gardée
// en mémoire (24 plages par machine et par mesure) ; la vérification est
// une requête instantanée par mesure toutes les 5 minutes.
package habitudes

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/heuresure"
)

// Mesure : une grandeur suivie, une valeur par machine.
type Mesure struct {
	// Nom : étiquette « mesure » des séries (lisible : il paraît dans le
	// résumé de l'alerte).
	Nom string
	// Expr : moyenne par machine sur une fenêtre ; %[1]s : filtre des
	// machines (instance=~"…"), %[2]s : fenêtre (1h, 15m).
	Expr string
	// Plancher : écart minimal au-dessus de l'habitude pour parler
	// d'« inhabituel » (évite les alertes pour 3 % de CPU de plus sur une
	// machine toujours calme).
	Plancher float64
	// PlancherBas > 0 : la baisse est suivie aussi (réseau : un service qui
	// ne reçoit plus rien), seulement si l'habitude est au-dessus.
	PlancherBas float64
}

// horsInterfaces : interfaces virtuelles (comme la courbe « Trafic »).
const horsInterfaces = `lo|veth.*|docker.*|br-.*|virbr.*|tap.*|fw.*`

// Mesures suivies. Les fenêtres [1h] des compteurs donnent la moyenne exacte
// de l'heure (rate sur l'heure entière), sans sous-requête.
var Mesures = []Mesure{
	{Nom: "CPU", Plancher: 20, // points de %
		Expr: `100 * (1 - avg by (instance) (rate(node_cpu_seconds_total{%[1]s, mode="idle"}[%[2]s])))`},
	{Nom: "mémoire", Plancher: 15, // points de %
		Expr: `100 * (1 - sum by (instance) (avg_over_time(node_memory_MemAvailable_bytes{%[1]s}[%[2]s])) / sum by (instance) (avg_over_time(node_memory_MemTotal_bytes{%[1]s}[%[2]s])))`},
	{Nom: "réseau", Plancher: 20e6, PlancherBas: 2e6, // bit/s
		Expr: `8 * (sum by (instance) (rate(node_network_receive_bytes_total{%[1]s, device!~"` + horsInterfaces + `"}[%[2]s])) + sum by (instance) (rate(node_network_transmit_bytes_total{%[1]s, device!~"` + horsInterfaces + `"}[%[2]s])))`},
	{Nom: "disque", Plancher: 20e6, // octets/s
		Expr: `sum by (instance) (rate(node_disk_read_bytes_total{%[1]s}[%[2]s])) + sum by (instance) (rate(node_disk_written_bytes_total{%[1]s}[%[2]s]))`},
}

// Réglages du calcul.
const (
	jours          = 14               // historique lu
	minValeurs     = 15               // valeurs (heures) au moins pour une habitude : ~5 jours
	paquet         = 20               // machines par requête (pic de mémoire d'une requête borné)
	rythmeCalcul   = 24 * time.Hour   // recalcul de l'habitude
	rythmeReessai  = time.Hour        // après un échec
	rythmeVerif    = 5 * time.Minute  // comparaison à l'habitude
	fenetreVerif   = "15m"            // moyenne comparée
	maxMachines    = 2000             // au-delà, rien (grand parc : coût)
	ageMaxEtat     = 15 * time.Minute // état trop vieux (lecture en échec) : plus écrit
	quantileBas    = 0.10
	quantileHaut   = 0.90
	baisseDiviseur = 4 // « bien plus bas » : sous le quart du bas habituel
)

// Plage : habitude d'une heure de la journée (10 % et 90 % des moyennes
// horaires des 14 derniers jours, heures voisines comprises).
type Plage struct {
	Bas, Mediane, Haut float64
	N                  int
}

// Connue : assez de valeurs pour parler d'habitude.
func (p Plage) Connue() bool { return p.N >= minValeurs }

// LimiteHaute : au-dessus, c'est inhabituel (haut habituel, plus la moitié
// de l'écart habituel, et au moins le plancher).
func (m Mesure) LimiteHaute(p Plage) float64 {
	return p.Haut + math.Max(m.Plancher, (p.Haut-p.Bas)/2)
}

// LimiteBasse : en dessous, c'est inhabituel ; seulement pour les mesures
// suivies à la baisse, quand l'habitude est assez haute.
func (m Mesure) LimiteBasse(p Plage) (float64, bool) {
	if m.PlancherBas <= 0 || p.Bas < m.PlancherBas {
		return 0, false
	}
	return p.Bas / baisseDiviseur, true
}

// Etat : dernière comparaison d'une machine pour une mesure.
type Etat struct {
	Instance, Mesure string
	Valeur, Haut     float64
	Bas              float64
	AvecBas          bool
}

// Lecteur : lecture des métriques (brut et agrégé, selon la période).
type Lecteur interface {
	Instant(ctx context.Context, expr string, t time.Time) ([]alertes.Echantillon, error)
	Plage(ctx context.Context, expr string, debut, fin time.Time, pas time.Duration) ([]alertes.Courbe, time.Duration, error)
}

// Suivi : habitudes en mémoire et dernière comparaison.
type Suivi struct {
	Lecteur  Lecteur
	Machines func(ctx context.Context) []string // machines à suivre
	Fuseau   func() *time.Location              // heure de la journée (fuseau de l'interface)
	Journal  *slog.Logger

	mu        sync.RWMutex
	habitudes map[cle]*[24]Plage
	calculeLe time.Time // dernier calcul (réussi ou non)
	reussi    bool
	etats     []Etat
	essaiLe   time.Time // dernière comparaison, réussie ou non
	verifieLe time.Time // dernière réussie
}

type cle struct{ instance, mesure string }

// reNom : noms de machines acceptés dans un filtre (les autres sont ignorés).
var reNom = regexp.MustCompile(`^[A-Za-z0-9 ._:/@+-]{1,128}$`)

func (s *Suivi) fuseau() *time.Location {
	if s.Fuseau != nil {
		if l := s.Fuseau(); l != nil {
			return l
		}
	}
	return time.Local
}

func (s *Suivi) journal() *slog.Logger {
	if s.Journal == nil {
		return slog.New(slog.DiscardHandler)
	}
	return s.Journal
}

// Boucle : un tour par minute (le calcul et la comparaison ont leur rythme).
func (s *Suivi) Boucle(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		s.Tour(ctx, heuresure.Maintenant())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Tour : recalcul de l'habitude s'il est dû, puis comparaison si elle est due.
func (s *Suivi) Tour(ctx context.Context, t time.Time) {
	if s.Lecteur == nil || s.Machines == nil {
		return
	}
	s.mu.RLock()
	attente := rythmeCalcul
	if !s.reussi {
		attente = rythmeReessai
	}
	calcul := s.calculeLe.IsZero() || t.Sub(s.calculeLe) >= attente
	verif := s.essaiLe.IsZero() || t.Sub(s.essaiLe) >= rythmeVerif
	s.mu.RUnlock()
	if !calcul && !verif {
		return
	}
	machines := paquets(s.Machines(ctx))
	if calcul {
		h, err := s.calculer(ctx, machines, t)
		s.mu.Lock()
		s.calculeLe, s.reussi = t, err == nil
		if err == nil {
			s.habitudes = h
		}
		s.mu.Unlock()
		if err != nil {
			s.journal().Warn("habitudes : calcul impossible", "err", err)
		}
	}
	etats, err := s.comparer(ctx, machines, t)
	if err != nil {
		s.journal().Warn("habitudes : comparaison impossible", "err", err)
	}
	s.mu.Lock()
	s.essaiLe = t
	if err == nil { // sinon les états d'avant s'effacent au bout de ageMaxEtat
		s.verifieLe, s.etats = t, etats
	}
	s.mu.Unlock()
}

// Etats : dernière comparaison (rien si elle date : lecture en échec).
func (s *Suivi) Etats(t time.Time) []Etat {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.verifieLe.IsZero() || t.Sub(s.verifieLe) > ageMaxEtat {
		return nil
	}
	return s.etats
}

// Bande : habitude (bas, haut) aux instants x (secondes Unix) pour une
// machine et une mesure ; nil quand elle n'est pas connue. Pour la zone
// grise des courbes.
func (s *Suivi) Bande(instance, mesure string, x []int64) (bas, haut []*float64) {
	s.mu.RLock()
	h := s.habitudes[cle{instance, mesure}]
	s.mu.RUnlock()
	if h == nil {
		return nil, nil
	}
	loc := s.fuseau()
	bas, haut = make([]*float64, len(x)), make([]*float64, len(x))
	connue := false
	for i, ts := range x {
		p := h[time.Unix(ts, 0).In(loc).Hour()]
		if !p.Connue() {
			continue
		}
		b, hh := p.Bas, p.Haut
		bas[i], haut[i] = &b, &hh
		connue = true
	}
	if !connue {
		return nil, nil
	}
	return bas, haut
}

// MesureNommee : la mesure de ce nom.
func MesureNommee(nom string) (Mesure, bool) {
	for _, m := range Mesures {
		if m.Nom == nom {
			return m, true
		}
	}
	return Mesure{}, false
}

// paquets : machines triées, par paquets de 20, en filtres PromQL.
func paquets(noms []string) []string {
	var ok []string
	for _, n := range noms {
		if reNom.MatchString(n) {
			ok = append(ok, n)
		}
	}
	if len(ok) == 0 || len(ok) > maxMachines {
		return nil
	}
	sort.Strings(ok)
	ok = slices.Compact(ok)
	var out []string
	for i := 0; i < len(ok); i += paquet {
		fin := min(i+paquet, len(ok))
		parts := make([]string, 0, fin-i)
		for _, n := range ok[i:fin] {
			// Expression régulière d'égalités, dans une chaîne PromQL.
			parts = append(parts, strings.ReplaceAll(regexp.QuoteMeta(n), `\`, `\\`))
		}
		out = append(out, `instance=~"`+strings.Join(parts, "|")+`"`)
	}
	return out
}

// calculer : habitudes de toutes les machines, d'après les 14 derniers jours.
func (s *Suivi) calculer(ctx context.Context, filtres []string, t time.Time) (map[cle]*[24]Plage, error) {
	loc := s.fuseau()
	fin := t.Truncate(time.Hour)
	debut := fin.Add(-jours * 24 * time.Hour)
	// Moyennes horaires par machine, rangées par heure de la journée.
	valeurs := map[cle]*[24][]float64{}
	for _, m := range Mesures {
		for _, f := range filtres {
			courbes, _, err := s.Lecteur.Plage(ctx, fmt.Sprintf(m.Expr, f, "1h"), debut, fin, time.Hour)
			if err != nil {
				return nil, fmt.Errorf("%s : %w", m.Nom, err)
			}
			for _, cb := range courbes {
				inst := cb.Etiquettes.Get("instance")
				if inst == "" {
					continue
				}
				k := cle{inst, m.Nom}
				v := valeurs[k]
				if v == nil {
					v = &[24][]float64{}
					valeurs[k] = v
				}
				for i, ts := range cb.T {
					x := cb.V[i]
					if math.IsNaN(x) || math.IsInf(x, 0) {
						continue
					}
					// Point à T : moyenne de l'heure (T-1h, T].
					h := time.UnixMilli(ts).Add(-30 * time.Minute).In(loc).Hour()
					v[h] = append(v[h], x)
				}
			}
		}
	}
	out := make(map[cle]*[24]Plage, len(valeurs))
	for k, v := range valeurs {
		var p [24]Plage
		connue := false
		for h := range 24 {
			// Heure voisine comprise : 3 valeurs par jour, habitude plus stable.
			var tous []float64
			for _, d := range []int{23, 0, 1} {
				tous = append(tous, v[(h+d)%24]...)
			}
			p[h] = plage(tous)
			connue = connue || p[h].Connue()
		}
		if connue {
			out[k] = &p
		}
	}
	return out, nil
}

// plage : 10 %, médiane et 90 % des valeurs.
func plage(v []float64) Plage {
	if len(v) == 0 {
		return Plage{}
	}
	slices.Sort(v)
	q := func(f float64) float64 {
		pos := f * float64(len(v)-1)
		i := int(pos)
		if i+1 >= len(v) {
			return v[len(v)-1]
		}
		return v[i] + (v[i+1]-v[i])*(pos-float64(i))
	}
	return Plage{Bas: q(quantileBas), Mediane: q(0.5), Haut: q(quantileHaut), N: len(v)}
}

// comparer : moyenne des 15 dernières minutes de chaque machine, et limites
// de l'heure en cours (seulement là où l'habitude est connue).
func (s *Suivi) comparer(ctx context.Context, filtres []string, t time.Time) ([]Etat, error) {
	s.mu.RLock()
	habitudes := s.habitudes
	s.mu.RUnlock()
	if len(habitudes) == 0 {
		return nil, nil
	}
	h := t.In(s.fuseau()).Hour()
	var out []Etat
	for _, m := range Mesures {
		for _, f := range filtres {
			ech, err := s.Lecteur.Instant(ctx, fmt.Sprintf(m.Expr, f, fenetreVerif), t)
			if err != nil {
				return nil, fmt.Errorf("%s : %w", m.Nom, err)
			}
			for _, e := range ech {
				inst := e.Etiquettes.Get("instance")
				hab := habitudes[cle{inst, m.Nom}]
				if hab == nil || !hab[h].Connue() || math.IsNaN(e.Valeur) || math.IsInf(e.Valeur, 0) {
					continue
				}
				et := Etat{Instance: inst, Mesure: m.Nom, Valeur: e.Valeur, Haut: m.LimiteHaute(hab[h])}
				et.Bas, et.AvecBas = m.LimiteBasse(hab[h])
				out = append(out, et)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Instance != out[j].Instance {
			return out[i].Instance < out[j].Instance
		}
		return out[i].Mesure < out[j].Mesure
	})
	return out, nil
}
