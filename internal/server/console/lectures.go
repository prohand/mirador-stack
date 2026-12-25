// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"sync/atomic"
)

// Suivi des lectures d'un calcul (bug 46) : une page ou un compteur fait de
// nombreuses lectures (base, métriques) ; une seule ratée suffit pour que le
// résultat soit incomplet. Le suivi voyage dans le contexte : chaque lecture
// ratée y laisse une marque, sans changer toutes les fonctions.

type cleSuivi struct{}

type suiviLectures struct {
	ratee     atomic.Bool // au moins une lecture a échoué
	passagere atomic.Bool // page quittée ou serveur occupé : ne rien garder
}

// errSansMetriques : la console tourne sans métriques. Ce n'est pas une
// lecture ratée, il n'y a rien à lire.
var errSansMetriques = errors.New("métriques indisponibles")

func suivreLectures(ctx context.Context) (context.Context, *suiviLectures) {
	s := &suiviLectures{}
	return context.WithValue(ctx, cleSuivi{}, s), s
}

// noterLecture : marque une lecture ratée dans le suivi, s'il y en a un.
func noterLecture(ctx context.Context, err error) {
	if err == nil || errors.Is(err, errSansMetriques) {
		return
	}
	if s, ok := ctx.Value(cleSuivi{}).(*suiviLectures); ok {
		s.ratee.Store(true)
		if lecturePassagere(ctx, err) {
			s.passagere.Store(true)
		}
	}
}

// lectureRatee : marque la lecture et l'écrit dans le journal du serveur.
func (c *Console) lectureRatee(ctx context.Context, quoi string, err error) {
	if err != nil {
		noterLecture(ctx, err)
		c.journal.Warn(quoi, "erreur", err)
	}
}
