// SPDX-License-Identifier: GPL-3.0-or-later

// Package annonces prévient les pages ouvertes que quelque chose a changé
// (SPEC § 524) : alerte qui commence, sonde qui tombe, conteneur arrêté… Il ne
// transporte que le sujet, jamais le contenu : la page redemande son bloc, avec
// les droits du compte. Sans page ouverte, une annonce ne coûte rien.
package annonces

import (
	"strings"
	"sync"
)

// Sujet : ce qui a changé (plusieurs à la fois possibles).
type Sujet uint16

const (
	Alertes Sujet = 1 << iota
	Sondes
	Machines
	Conteneurs
	Evenements
	Crowdsec
	Taches   // tâches planifiées et sauvegardes (SPEC § 527)
	Tunnels  // sites Pangolin (SPEC § 527)
	Domaines // DNS, registre et certificats publics relus (SPEC § 534)
	// Tout : action faite dans l'interface, sans détail.
	Tout = Alertes | Sondes | Machines | Conteneurs | Evenements | Crowdsec | Taches | Tunnels | Domaines
)

var noms = [...]string{"alertes", "sondes", "machines", "conteneurs", "evenements", "crowdsec", "taches", "tunnels", "domaines"}

// String : noms lus par les pages (data-vivant), séparés par des espaces.
func (s Sujet) String() string {
	var l []string
	for i, n := range noms {
		if s&(1<<i) != 0 {
			l = append(l, n)
		}
	}
	return strings.Join(l, " ")
}

// Centre : pages abonnées.
type Centre struct {
	mu      sync.Mutex
	abonnes map[*Abonne]struct{}
}

// Abonne : une page ouverte. C reçoit un signal quand il y a du nouveau, lu
// ensuite par Prendre : une rafale ne fait qu'un signal.
type Abonne struct {
	C     chan struct{}
	voit  func(machine string) bool
	neufs Sujet // protégé par Centre.mu
}

// Nouveau : centre sans abonné.
func Nouveau() *Centre { return &Centre{abonnes: map[*Abonne]struct{}{}} }

// Abonner : voit limite un compte à ses machines (nil : tout).
func (c *Centre) Abonner(voit func(machine string) bool) *Abonne {
	a := &Abonne{C: make(chan struct{}, 1), voit: voit}
	c.mu.Lock()
	c.abonnes[a] = struct{}{}
	c.mu.Unlock()
	return a
}

// Quitter : page fermée.
func (c *Centre) Quitter(a *Abonne) {
	c.mu.Lock()
	delete(c.abonnes, a)
	c.mu.Unlock()
}

// Dire annonce un changement. machine : celle qui est touchée, vide si on ne
// sait pas (un compte limité ne reçoit alors rien). Ne bloque jamais.
func (c *Centre) Dire(s Sujet, machine string) {
	if c == nil || s == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for a := range c.abonnes {
		if a.voit != nil && (machine == "" || !a.voit(machine)) {
			continue
		}
		a.neufs |= s
		select {
		case a.C <- struct{}{}:
		default: // signal déjà en attente
		}
	}
}

// Prendre : sujets annoncés depuis le dernier appel.
func (c *Centre) Prendre(a *Abonne) Sujet {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := a.neufs
	a.neufs = 0
	return s
}
