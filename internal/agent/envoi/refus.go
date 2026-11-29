// SPDX-License-Identifier: GPL-3.0-or-later

package envoi

import (
	"log/slog"
	"net/http"
	"sync"
	"time"
)

// Token révoqué (revue du 29/11, A6) : le serveur répond 401 ou 403 à
// chaque envoi. Avant, l'agent réessayait sans fin, sans message clair, et
// réécrivait son tampon disque en boucle (usure d'une carte SD) pour des
// lots qui seraient refusés de toute façon.
//
// Refus suit ces réponses, en commun pour les envois (métriques, logs) et le
// battement. Après DelaiTokenRefuse de refus d'affilée :
//   - une erreur claire au journal, une fois par heure ;
//   - battement et envois espacés à RythmeTokenRefuse ;
//   - plus d'écriture sur le tampon disque.
//
// Une seule réponse acceptée (2xx) remet tout à zéro.
// Coût : un verrou et deux dates ; rien sur le disque ni le réseau.
type Refus struct {
	// Journal : nil = journal par défaut.
	Journal *slog.Logger
	// Horloge : nil = time.Now (remplacée dans les tests).
	Horloge func() time.Time

	mu      sync.Mutex
	depuis  time.Time // premier refus d'affilée (zéro : token accepté)
	dernier time.Time // dernière erreur écrite au journal
}

const (
	// DelaiTokenRefuse : refus d'affilée avant de considérer le token
	// comme révoqué.
	DelaiTokenRefuse = time.Hour
	// RythmeTokenRefuse : rythme du battement et des envois ensuite.
	RythmeTokenRefuse = 5 * time.Minute
	// rythmeMessageRefus : au plus une erreur au journal par heure.
	rythmeMessageRefus = time.Hour
)

func (r *Refus) maintenant() time.Time {
	if r.Horloge != nil {
		return r.Horloge()
	}
	return time.Now()
}

// Noter : à appeler après chaque réponse du serveur (code HTTP). 401 et 403
// comptent comme refus ; 2xx remet à zéro ; les autres codes (panne,
// limite) ne changent rien. Sans effet sur un Refus nil.
func (r *Refus) Noter(code int) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	maintenant := r.maintenant()
	switch {
	case code >= 200 && code < 300:
		if !r.depuis.IsZero() && maintenant.Sub(r.depuis) >= DelaiTokenRefuse {
			r.journal().Info("token de nouveau accepté par le serveur", "refuse_depuis", r.depuis.Format(time.DateTime))
		}
		r.depuis, r.dernier = time.Time{}, time.Time{}
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		if r.depuis.IsZero() {
			r.depuis = maintenant
		}
		duree := maintenant.Sub(r.depuis)
		if duree < DelaiTokenRefuse || (!r.dernier.IsZero() && maintenant.Sub(r.dernier) < rythmeMessageRefus) {
			return
		}
		r.dernier = maintenant
		r.journal().Error("token refusé depuis "+r.depuis.Format(time.DateTime)+" : ré-enrôler la machine",
			"duree", duree.Round(time.Minute).String(), "code", code,
			"effet", "envois et battement espacés à 5 min, tampon disque arrêté")
	}
}

// Actif : le token est refusé depuis au moins DelaiTokenRefuse (faux sur
// un Refus nil).
func (r *Refus) Actif() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.depuis.IsZero() && r.maintenant().Sub(r.depuis) >= DelaiTokenRefuse
}

func (r *Refus) journal() *slog.Logger {
	if r.Journal != nil {
		return r.Journal
	}
	return slog.Default()
}
