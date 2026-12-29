// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"sync"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/annonces"
)

// Pages ouvertes prévenues des changements vus par le serveur (SPEC § 524).

// annonceur transmet les alertes à l'aiguillage, puis prévient les pages. Les
// alertes sont déjà en base : la page qui recharge les trouve.
type annonceur struct {
	suite alertes.Recepteur
	c     *annonces.Centre
}

func (s *Serveur) annonceur(suite alertes.Recepteur) alertes.Recepteur {
	return annonceur{suite, s.annonces}
}

func (a annonceur) Recevoir(evs []alertes.Evenement) {
	a.suite.Recevoir(evs)
	for i := range evs {
		a.c.Dire(annonces.Alertes, evs[i].Alerte.Machine())
	}
}

// absenceMuette : comme « Muette » dans l'interface.
const absenceMuette = 5 * time.Minute

// revenues : heure du dernier relevé de chaque machine.
type revenues struct {
	mu sync.Mutex
	m  map[int64]time.Time
}

// noter : vrai pour le premier relevé d'une machine, ou après 5 min de silence.
func (r *revenues) noter(machine int64, t time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	avant, vue := r.m[machine]
	if r.m == nil {
		r.m = map[int64]time.Time{}
	}
	r.m[machine] = t
	return !vue || t.Sub(avant) > absenceMuette
}
