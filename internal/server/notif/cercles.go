// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
)

// Alertes qui se taisent l'une l'autre (revue du 02/01).
//
// Deux machines qui dépendent l'une de l'autre, ou une inhibition dont la
// source est aussi la cible : chaque alerte était tue par l'autre, et aucun
// message ne partait. Maintenant, une alerte n'est jamais tue par une alerte
// qu'elle fait taire elle-même, directement ou par d'autres : celles d'un même
// « cercle » partent toutes. Une alerte hors du cercle reste tue, puisque au
// moins une de celles du cercle est annoncée.

// tueuses : alertes actives qui en font taire d'autres pour la même raison
// (même machine en panne, ou même inhibition et mêmes valeurs « égales »).
type tueuses struct {
	liste    []*alertes.Alerte
	premiere *alertes.Alerte
	autre    *alertes.Alerte // la première d'un autre cercle que premiere ; nil : toutes du même
}

func ajouterTueuse(m map[string]*tueuses, cle string, a *alertes.Alerte) {
	t := m[cle]
	if t == nil {
		t = &tueuses{premiere: a}
		m[cle] = t
	}
	t.liste = append(t.liste, a)
}

// pour : l'alerte qui fait taire a ; nil si aucune, ou si toutes sont
// elles-mêmes tues par a.
func (t *tueuses) pour(a *alertes.Alerte, cercle map[labels.Labels]int32) *alertes.Alerte {
	if t == nil {
		return nil
	}
	// Sans cercle (0) : a ne fait taire personne.
	if c := cercle[a.Etiquettes]; c == 0 || c != cercle[t.premiere.Etiquettes] {
		return t.premiere
	}
	return t.autre
}

// chercherCercles : un numéro par cercle (composantes fortement connexes,
// méthode de Tarjan). Un nœud est une alerte qui en fait taire d'autres, ou un
// groupe de tueuses ; il mène à ce qui le fait taire. Passer par les groupes
// garde le calcul proportionnel au nombre d'alertes, même en pleine tempête.
func (s *Sourdine) chercherCercles(x *Actives) {
	x.cercle = map[labels.Labels]int32{}
	num := map[*tueuses]int{}
	parAlerte := map[labels.Labels]int{}
	var vers [][]int
	var noeuds []*alertes.Alerte
	var groupes []*tueuses
	noter := func(m map[string]*tueuses) {
		for _, t := range m {
			num[t] = len(vers)
			vers, groupes = append(vers, nil), append(groupes, t)
			for _, a := range t.liste {
				n, vu := parAlerte[a.Etiquettes]
				if !vu {
					n = len(vers)
					parAlerte[a.Etiquettes] = n
					vers, noeuds = append(vers, nil), append(noeuds, a)
				}
				vers[num[t]] = append(vers[num[t]], n)
			}
		}
	}
	noter(x.panne)
	for _, m := range x.source {
		noter(m)
	}
	for _, a := range noeuds {
		n := parAlerte[a.Etiquettes]
		for i := range s.dependances {
			d := &s.dependances[i]
			if t := x.panne[d.Parent]; t != nil && a.Machine() != d.Parent && d.enfant.touche(a, s.groupes, s.siteMachine) {
				vers[n] = append(vers[n], num[t])
			}
		}
		for i := range s.inhibitions {
			in := &s.inhibitions[i]
			if len(x.source[i]) == 0 || !correspond(in.fcible, a.Etiquettes) {
				continue
			}
			if t := x.source[i][cleEgales(in.Egales, a, s.siteMachine)]; t != nil {
				vers[n] = append(vers[n], num[t])
			}
		}
	}
	cercle := composantes(vers)
	for e, n := range parAlerte {
		x.cercle[e] = cercle[n]
	}
	for _, t := range groupes {
		for _, a := range t.liste[1:] {
			if x.cercle[a.Etiquettes] != x.cercle[t.premiere.Etiquettes] {
				t.autre = a
				break
			}
		}
	}
}

// composantes : numéro (à partir de 1) de la composante fortement connexe de
// chaque nœud. vers : voisins de chaque nœud.
func composantes(vers [][]int) []int32 {
	out := make([]int32, len(vers))
	ordre, bas := make([]int, len(vers)), make([]int, len(vers))
	var pile []int
	rang, numero := 0, int32(0)
	var visiter func(n int)
	visiter = func(n int) {
		rang++
		ordre[n], bas[n] = rang, rang
		pile = append(pile, n)
		for _, v := range vers[n] {
			if ordre[v] == 0 {
				visiter(v)
				bas[n] = min(bas[n], bas[v])
			} else if out[v] == 0 { // encore dans la pile
				bas[n] = min(bas[n], ordre[v])
			}
		}
		if bas[n] != ordre[n] {
			return
		}
		numero++
		for {
			v := pile[len(pile)-1]
			pile = pile[:len(pile)-1]
			out[v] = numero
			if v == n {
				return
			}
		}
	}
	for n := range vers {
		if ordre[n] == 0 {
			visiter(n)
		}
	}
	return out
}
