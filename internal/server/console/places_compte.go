// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/http"
	"sync"
	"time"
)

// Places par compte (SPEC § 305). Quelques pages gardent beaucoup de texte en
// mémoire jusqu'à ce que le navigateur l'ait reçu (logs, export). Chaque
// compte a un petit nombre de places pour elles : une demande de plus attend
// un peu, puis est refusée. Un compte ne peut pas prendre celles d'un autre.
type placesCompte struct {
	max int
	mu  sync.Mutex
	// parCompte : file de chaque compte (un canal vide par compte vu : le
	// nombre de comptes est petit).
	parCompte map[int64]chan struct{}
}

func nouvellesPlaces(max int) *placesCompte {
	return &placesCompte{max: max, parCompte: map[int64]chan struct{}{}}
}

// attentePlace : attente d'une place avant le refus.
const attentePlace = 5 * time.Second

// prendre : une place pour ce compte. liberer est à appeler quand la réponse
// est partie ; ok faux : aucune place libre à temps.
func (p *placesCompte) prendre(ctx context.Context, compte int64, attente time.Duration) (liberer func(), ok bool) {
	p.mu.Lock()
	places := p.parCompte[compte]
	if places == nil {
		places = make(chan struct{}, p.max)
		p.parCompte[compte] = places
	}
	p.mu.Unlock()
	select { // place libre : sans minuterie
	case places <- struct{}{}:
		return func() { <-places }, true
	default:
	}
	fin := time.NewTimer(attente)
	defer fin.Stop()
	select {
	case places <- struct{}{}:
		return func() { <-places }, true
	case <-fin.C:
	case <-ctx.Done():
	}
	return nil, false
}

// avecPlace : la page n'est faite qu'avec une place, gardée jusqu'à la fin de
// l'envoi (le gestionnaire ne rend la main qu'une fois la réponse écrite).
func avecPlace(p *placesCompte, f gestionnaire) gestionnaire {
	return func(q *req) {
		liberer, ok := p.prendre(q.r.Context(), q.u.ID, attentePlace)
		if !ok {
			http.Error(q.w, q.T("trop de pages demandées en même temps par ce compte : réessayer"), http.StatusServiceUnavailable)
			return
		}
		defer liberer()
		f(q)
	}
}

// placeFlux : une place de flux en direct pour ce compte, sans attendre ;
// refus déjà écrit si faux. Chaque sorte de flux a un nombre de places commun,
// dont un compte prend la moitié au plus (SPEC § 317).
func placeFlux(q *req, p *placesCompte) (liberer func(), ok bool) {
	liberer, ok = p.prendre(q.r.Context(), q.u.ID, 0)
	if !ok {
		http.Error(q.w, q.T("trop de pages en direct"), http.StatusTooManyRequests)
	}
	return liberer, ok
}
