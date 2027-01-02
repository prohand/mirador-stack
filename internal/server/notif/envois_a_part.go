// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"sync"
	"time"

	"mirador-stack/internal/gardien"
)

// Envois à part (SPEC § 625).
//
// Un serveur de mail qui accepte la connexion puis ne répond plus prend 30 s
// par message. Avant, ces 30 s étaient passées dans la boucle commune : en
// mode « tous les canaux », ou avec des destinataires par site, chaque alerte
// suivante attendait, même sur un canal qui marche.
//
// Maintenant, ces envois passent par une file propre à chaque canal : l'ordre
// est gardé sur le canal, et un canal muet ne retarde que lui-même. Celui qui
// envoie attend un peu (le cas normal finit avant), puis continue.

const (
	// attenteAPart : temps laissé à un envoi à part avant de passer à la
	// suite. Un canal qui marche répond bien avant.
	attenteAPart = 3 * time.Second
	// MaxAPart : envois en attente au plus par canal muet. Au-delà, les
	// nouveaux sont refusés (et notés dans l'historique des envois).
	MaxAPart = 200
)

// filesAPart : une file par canal, vidée par une goroutine qui s'arrête
// quand la file est vide.
type filesAPart struct {
	mu    sync.Mutex
	files map[string][]func()
}

// ajouter met f dans la file cle. Renvoie false si elle est pleine : f ne
// sera pas appelée.
func (l *filesAPart) ajouter(cle string, f func()) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.files == nil {
		l.files = map[string][]func(){}
	}
	file, enMarche := l.files[cle]
	if len(file) >= MaxAPart {
		return false
	}
	l.files[cle] = append(file, f)
	if !enMarche {
		go func() {
			defer gardien.Rattraper("envois de messages à part")
			l.vider(cle)
		}()
	}
	return true
}

// occupee : un envoi d'avant est encore en cours dans la file cle : ce canal
// est lent, l'attendre retarderait toutes les alertes suivantes.
func (l *filesAPart) occupee(cle string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, ok := l.files[cle]
	return ok
}

func (l *filesAPart) vider(cle string) {
	for {
		l.mu.Lock()
		file := l.files[cle]
		if len(file) == 0 {
			delete(l.files, cle)
			l.mu.Unlock()
			return
		}
		f := file[0]
		file[0] = nil
		l.files[cle] = file[1:]
		l.mu.Unlock()
		func() {
			defer gardien.Rattraper("envoi d'un message à part")
			f()
		}()
	}
}

// patienter : vrai si fini est fermé avant la fin du délai.
func patienter(ctx context.Context, fini <-chan struct{}, delai time.Duration) bool {
	t := time.NewTimer(delai)
	defer t.Stop()
	select {
	case <-fini:
		return true
	case <-t.C:
	case <-ctx.Done():
	}
	return false
}

// ctxEcriture : pour noter un envoi ou garder un message. Le délai de celui
// qui envoie a pu finir pendant l'attente d'un canal muet : sans contexte
// neuf, le message n'était ni gardé en file ni noté. Un arrêt du serveur,
// lui, reste un arrêt.
func ctxEcriture(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx.Err() == context.DeadlineExceeded {
		return context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	}
	return ctx, func() {}
}
