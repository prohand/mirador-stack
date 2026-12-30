// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"errors"
	"mirador-stack/internal/gardien"
	"sync"
	"time"
)

// lectureBornee : appels système qui peuvent rester bloqués (statfs sur un
// serveur NFS mort). Chacun est fait à part, avec un délai ; on n'attend pas
// plus, et on n'en relance pas un autre pour le même montage tant que le
// précédent n'est pas revenu. Partagé par Linux et FreeBSD.
type lectureBornee[T any] struct {
	mu      sync.Mutex
	enCours map[string]bool // montages dont le dernier appel n'est pas revenu
}

// lire : résultat de f pour ce montage ; faux si f échoue, dépasse le délai
// ou est encore bloqué depuis un passage précédent.
func (l *lectureBornee[T]) lire(montage string, delai time.Duration, f func() (T, error)) (v T, ok bool) {
	l.mu.Lock()
	if l.enCours[montage] {
		l.mu.Unlock()
		return v, false
	}
	if l.enCours == nil {
		l.enCours = map[string]bool{}
	}
	l.enCours[montage] = true
	l.mu.Unlock()

	type rendu struct {
		v   T
		err error
	}
	fini := make(chan rendu, 1)
	go func() {
		lu := rendu{err: errors.New("erreur imprévue")}
		defer func() {
			l.mu.Lock()
			delete(l.enCours, montage)
			l.mu.Unlock()
			fini <- lu
		}()
		defer gardien.Rattraper("relevé : partages")
		lu.v, lu.err = f()
	}()
	t := time.NewTimer(delai)
	defer t.Stop()
	select {
	case r := <-fini:
		return r.v, r.err == nil
	case <-t.C:
		return v, false
	}
}

const (
	delaiLocal   = 2 * time.Second // statfs d'un montage local (normalement immédiat)
	delaiDistant = 5 * time.Second // NFS, SMB…
)
