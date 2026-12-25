// SPDX-License-Identifier: GPL-3.0-or-later

// Package anciens : mémoire bornée de ce qui a déjà été accepté puis n'est
// plus demandé (textes attendus des checks de l'agent et des sondes du
// collecteur, revue du 25/12, n° 31).
//
// Un texte attendu nouveau n'est accepté qu'une fois par heure (SPEC § 181
// et § 230). Avant cette mémoire, une sonde mise en pause était oubliée :
// à la reprise, elle comptait comme nouvelle, et trois sondes reprises
// ensemble mettaient deux heures à repartir.
//
// La garde reste entière : seul un texte DÉJÀ accepté revient sans attendre,
// un seul par sonde (le dernier). Un serveur compromis ne peut donc poser
// aucune question nouvelle, seulement reposer une question qu'il pouvait
// garder en service.
package anciens

import (
	"cmp"
	"maps"
	"slices"
	"time"
)

// Duree : au-delà, un texte plus demandé est oublié (il redevient nouveau).
const Duree = 30 * 24 * time.Hour

// Garde : valeur acceptée, et date où elle a quitté la configuration
// (secondes Unix).
type Garde[T any] struct {
	Valeur T     `json:"valeur"`
	Le     int64 `json:"le"`
}

// Connus : valeurs acceptées, en service ou encore en mémoire (celle en
// service l'emporte).
func Connus[T any](enService map[string]T, memoire map[string]Garde[T], maintenant time.Time) map[string]T {
	out := make(map[string]T, len(enService)+len(memoire))
	for cle, g := range memoire {
		if !perimee(g.Le, maintenant) {
			out[cle] = g.Valeur
		}
	}
	maps.Copy(out, enService)
	return out
}

// Suite : mémoire après une nouvelle configuration. avant et apres : valeurs
// en service avant et après ; max : nombre gardé au plus (les plus récentes).
// nil s'il n'y a rien à garder.
func Suite[T any](memoire map[string]Garde[T], avant, apres map[string]T, maintenant time.Time, max int) map[string]Garde[T] {
	out := map[string]Garde[T]{}
	for cle, g := range memoire {
		if _, en := apres[cle]; !en && !perimee(g.Le, maintenant) {
			// Date future (horloge revenue en arrière) : comptée d'aujourd'hui.
			g.Le = min(g.Le, maintenant.Unix())
			out[cle] = g
		}
	}
	for cle, v := range avant {
		if _, en := apres[cle]; !en {
			out[cle] = Garde[T]{Valeur: v, Le: maintenant.Unix()}
		}
	}
	if len(out) > max {
		cles := slices.SortedFunc(maps.Keys(out), func(a, b string) int {
			return cmp.Or(cmp.Compare(out[b].Le, out[a].Le), cmp.Compare(a, b))
		})
		for _, cle := range cles[max:] {
			delete(out, cle)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func perimee(le int64, maintenant time.Time) bool {
	return maintenant.Sub(time.Unix(le, 0)) > Duree
}
