// SPDX-License-Identifier: GPL-3.0-or-later

package logs

import (
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"mirador-stack/internal/protocole"
)

// Attente entre deux envois de logs (SPEC § 469).
const (
	// AttenteCourte : une erreur dans le lot, une page « en direct » ouverte,
	// ou un ancien serveur qui ne dit rien.
	AttenteCourte = 2 * time.Second
	// AttenteLongue : au plus, quoi que dise le serveur.
	AttenteLongue = 10 * time.Second
)

// Cadence : attente que le serveur a donnée avec sa dernière réponse.
type Cadence struct{ ns atomic.Int64 }

// Reponse lit l'en-tête de la réponse à un lot de logs.
func (c *Cadence) Reponse(h http.Header) {
	s, err := strconv.Atoi(h.Get(protocole.EnteteLogsAttente))
	if err != nil || s < 0 {
		s = 0
	}
	c.ns.Store(int64(min(time.Duration(min(s, 60))*time.Second, AttenteLongue)))
}

// Attente avant d'envoyer un lot ; urgent : il a une ligne d'erreur.
func (c *Cadence) Attente(urgent bool) time.Duration {
	if urgent {
		return AttenteCourte
	}
	return max(time.Duration(c.ns.Load()), AttenteCourte)
}
