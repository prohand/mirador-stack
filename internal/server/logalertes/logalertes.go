// SPDX-License-Identifier: GPL-3.0-or-later

// Package logalertes : alertes sur les logs écrites par les administrateurs
// (SPEC § 354). Une recherche de la page Logs, un nombre de lignes et une
// durée. Les lignes sont comptées quand elles arrivent : les logs déjà
// rangés ne sont jamais relus pour une alerte.
package logalertes

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/server/stockage"
	"mirador-stack/internal/server/stockage/journaux"
)

// Bornes.
const (
	MaxRegles   = 30
	MaxMinutes  = 60
	MaxSeuil    = 1_000_000
	maxMachines = 2000 // machines suivies par règle ; au-delà : « autres »
	autres      = "autres"
)

// Regle : une alerte active.
type Regle struct {
	ID      int64
	Nom     string
	Gravite string // critical, warning, info
	Seuil   int
	Minutes int
	Requete journaux.Requete
}

// anneau : lignes par minute sur l'heure.
type anneau struct {
	n       [MaxMinutes]int
	minutes [MaxMinutes]int64
}

type suivie struct {
	Regle
	filtre   *journaux.FiltreLigne
	machines map[string]*anneau
}

// Suivi : compteurs des règles actives.
type Suivi struct {
	mu     sync.Mutex
	regles []*suivie
}

// Definir remplace les règles. Celle dont la recherche n'a pas changé garde
// ses compteurs.
func (s *Suivi) Definir(rs []Regle, memes func(id int64) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	avant := map[int64]*suivie{}
	for _, r := range s.regles {
		avant[r.ID] = r
	}
	s.regles = nil
	for _, r := range rs[:min(len(rs), MaxRegles)] {
		n := &suivie{Regle: r, filtre: journaux.NouveauFiltreLigne(r.Requete), machines: map[string]*anneau{}}
		if a := avant[r.ID]; a != nil && memes != nil && memes(r.ID) {
			n.machines = a.machines
		}
		s.regles = append(s.regles, n)
	}
}

// Lignes : appelée avec les lignes de logs écrites.
func (s *Suivi) Lignes(ls []stockage.Ligne, t time.Time) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.regles) == 0 {
		return
	}
	maintenant := t.Unix() / 60
	for i := range ls {
		l := &ls[i]
		m := l.T / 60_000
		if m > maintenant {
			m = maintenant // horloge de la machine en avance
		}
		if maintenant-m >= MaxMinutes {
			continue // rattrapage d'un long arrêt : pas une alerte de maintenant
		}
		bas := ""
		for _, r := range s.regles {
			if !r.filtre.Garde(l, &bas) {
				continue
			}
			h := l.Champs["host"]
			a := r.machines[h]
			if a == nil {
				if len(r.machines) >= maxMachines {
					h = autres
				}
				if a = r.machines[h]; a == nil {
					a = &anneau{}
					r.machines[strings.Clone(h)] = a
				}
			}
			k := m % MaxMinutes
			if a.minutes[k] != m {
				if a.minutes[k] > m {
					continue
				}
				a.minutes[k], a.n[k] = m, 0
			}
			a.n[k]++
		}
	}
}

// Depassement : une règle atteinte sur une machine.
type Depassement struct {
	Regle   string
	Gravite string
	Machine string
	N       int
	Seuil   int
	Minutes int
}

// Depassements : règles atteintes maintenant, triées ; oublie les machines
// sans ligne depuis une heure.
func (s *Suivi) Depassements(t time.Time) []Depassement {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	maintenant := t.Unix() / 60
	var out []Depassement
	for _, r := range s.regles {
		for h, a := range r.machines {
			n, vivant := 0, false
			for k, m := range a.minutes {
				if a.n[k] == 0 || maintenant-m >= MaxMinutes {
					continue
				}
				vivant = true
				if maintenant-m <= int64(r.Minutes) { // la minute en cours n'est pas finie
					n += a.n[k]
				}
			}
			if !vivant {
				delete(r.machines, h)
			} else if n >= r.Seuil {
				out = append(out, Depassement{r.Nom, r.Gravite, h, n, r.Seuil, r.Minutes})
			}
		}
	}
	slices.SortFunc(out, func(a, b Depassement) int {
		return cmp.Or(cmp.Compare(a.Regle, b.Regle), cmp.Compare(a.Machine, b.Machine))
	})
	return out
}
