// SPDX-License-Identifier: GPL-3.0-or-later

// Package direct : mode « en direct » de la page d'une machine (SPEC § 97).
//
// Tant qu'une page regarde une machine (abonné), le serveur demande à son
// agent un relevé par seconde. Les relevés restent en mémoire (5 min par
// machine au plus) : ils ne sont jamais écrits dans la base de métriques.
//
// Déroulé :
//   - la page s'abonne (Abonner) : la demande est posée pour 30 s et l'agent
//     de la machine est réveillé (Signal) s'il attend sa configuration ;
//   - l'agent envoie ses relevés (Recevoir) ; chaque relevé prolonge la
//     demande de 30 s tant qu'une page regarde ;
//   - la page part : plus rien ne prolonge, l'agent s'arrête dans les 30 s.
//     Tant qu'elle reste, la demande reste posée, relevé reçu ou non (un
//     agent qui revient après une coupure reprend le direct, SPEC § 183).
//
// Page « Bande passante » en direct (demande du 30/11) : une page regarde
// jusqu'à 20 machines à la fois (AbonnerReseau, une seule place parmi les
// 50) et ne lit que le réseau. Tant qu'aucune page de machine ne regarde
// aussi, l'agent est prié de ne relever que le réseau (Reseau) : pas de
// parcours des processus. Le relevé complet gagne dès qu'une page de la
// machine est ouverte.
package direct

import (
	"sync"
	"time"

	"mirador-stack/internal/protocole"
)

const (
	// Garde : durée d'une demande, prolongée à chaque relevé tant qu'une page regarde.
	Garde = 30 * time.Second
	// Gardes : relevés gardés par machine (5 min à une seconde).
	Gardes = 300
	// MaxAbonnes : pages ouvertes en direct, toutes machines (borne mémoire et connexions).
	MaxAbonnes = 50
	// oubli : une machine sans page ni relevé depuis ce délai est oubliée.
	oubli = 10 * time.Minute
)

// Abonne : une page qui regarde une machine (C), ou la page Bande passante
// qui en regarde plusieurs (reseau : elle lit Dernier chaque seconde).
type Abonne struct {
	C        chan protocole.Direct // relevés complets (perdus si la page ne suit pas)
	machine  int64
	machines []int64 // page Bande passante
	reseau   bool
}

// MaxMachinesReseau : machines regardées au plus par une page Bande passante.
const MaxMachinesReseau = 20

type etat struct {
	expire  time.Time
	points  []protocole.Direct // du plus ancien au plus récent
	abonnes map[*Abonne]struct{}
	signal  chan struct{} // fermé pour réveiller l'agent
	vu      time.Time     // dernier relevé ou dernier abonnement
}

// Hub : état du direct de toutes les machines.
type Hub struct {
	mu         sync.Mutex
	machines   map[int64]*etat
	nbAbonnes  int
	maintenant func() time.Time
	menageLe   time.Time // dernier ménage (oublier)
}

// Nouveau prépare le hub.
func Nouveau() *Hub {
	return &Hub{machines: map[int64]*etat{}, maintenant: time.Now}
}

// etatDe : état de la machine (créé au besoin) ; vu est mis à jour : une
// machine dont l'agent attend sa configuration n'est jamais oubliée (sinon
// le canal sur lequel il attend serait perdu et il ne serait plus réveillé).
func (h *Hub) etatDe(machine int64) *etat {
	// Ménage au plus une fois par minute, à chaque appel (les agents en
	// attente de configuration en font un régulièrement) : relecture du
	// 21/11, il n'avait lieu qu'à l'ouverture d'une page en direct.
	if t := h.maintenant(); t.Sub(h.menageLe) > time.Minute {
		h.menageLe = t
		h.oublier(t)
	}
	e := h.machines[machine]
	if e == nil {
		e = &etat{abonnes: map[*Abonne]struct{}{}, signal: make(chan struct{})}
		h.machines[machine] = e
	}
	e.vu = h.maintenant()
	return e
}

// oublier : machines sans page ni relevé depuis longtemps (appelé sous
// verrou). Une machine dont l'agent attend encore sa configuration reste
// (son canal de réveil), mais ses relevés (jusqu'à 300) sont rendus quand
// le direct est fini depuis plus de 10 min.
func (h *Hub) oublier(t time.Time) {
	for id, e := range h.machines {
		switch {
		case len(e.abonnes) > 0:
		case t.Sub(e.vu) > oubli:
			delete(h.machines, id)
		case e.points != nil && t.Sub(e.expire) > oubli:
			e.points = nil
		}
	}
}

// Abonner : une page commence à regarder une machine. Renvoie les relevés
// déjà en mémoire (pour remplir les courbes tout de suite) ; nil, false si
// trop de pages sont déjà ouvertes en direct.
func (h *Hub) Abonner(machine int64) (*Abonne, []protocole.Direct, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.nbAbonnes >= MaxAbonnes {
		return nil, nil, false
	}
	t := h.maintenant()
	h.oublier(t)
	e := h.etatDe(machine)
	a := &Abonne{C: make(chan protocole.Direct, 8), machine: machine}
	e.abonnes[a] = struct{}{}
	h.nbAbonnes++
	h.reveiller(e, t)
	// Relevés complets seulement (ceux « réseau seulement » n'ont ni CPU
	// ni mémoire : ils feraient des creux dans les courbes).
	avant := make([]protocole.Direct, 0, len(e.points))
	for _, d := range e.points {
		if !d.Reseau {
			avant = append(avant, d)
		}
	}
	return a, avant, true
}

// reveiller : demande posée (ou prolongée) pour 30 s et agent réveillé
// (appelé sous verrou).
func (h *Hub) reveiller(e *etat, t time.Time) {
	e.vu = t
	if e.expire.Before(t.Add(Garde)) {
		e.expire = t.Add(Garde)
	}
	// Réveille l'agent qui attend sa configuration.
	close(e.signal)
	e.signal = make(chan struct{})
}

// AbonnerReseau : la page Bande passante commence à regarder ces machines
// (20 au plus, doublons retirés). Une seule place parmi les MaxAbonnes ;
// false si elles sont toutes prises ou si la liste est vide ou trop longue.
func (h *Hub) AbonnerReseau(machines []int64) (*Abonne, bool) {
	vues := map[int64]bool{}
	var ids []int64
	for _, m := range machines {
		if !vues[m] {
			vues[m] = true
			ids = append(ids, m)
		}
	}
	if len(ids) == 0 || len(ids) > MaxMachinesReseau {
		return nil, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.nbAbonnes >= MaxAbonnes {
		return nil, false
	}
	t := h.maintenant()
	h.oublier(t)
	a := &Abonne{machines: ids, reseau: true}
	for _, m := range ids {
		e := h.etatDe(m)
		e.abonnes[a] = struct{}{}
		h.reveiller(e, t)
	}
	h.nbAbonnes++
	return a, true
}

// Dernier : relevé le plus récent de la machine (réseau seulement ou
// complet), s'il y en a un.
func (h *Hub) Dernier(machine int64) (protocole.Direct, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if e := h.machines[machine]; e != nil && len(e.points) > 0 {
		return e.points[len(e.points)-1], true
	}
	return protocole.Direct{}, false
}

// Historique : débits (heure en ms, reçu, envoyé) des relevés de la machine
// plus récents que depuis (heure du serveur, ms), du plus ancien au plus
// récent : la page Bande passante remplit ses courbes tout de suite.
func (h *Hub) Historique(machine int64, depuis int64) [][3]float64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.machines[machine]
	if e == nil {
		return nil
	}
	var out [][3]float64
	for _, d := range e.points {
		if d.T > depuis {
			out = append(out, [3]float64{float64(d.T), d.NetRecu, d.NetEnvoye})
		}
	}
	return out
}

// Reseau : vrai quand seules des pages Bande passante regardent la machine :
// l'agent peut ne relever que le réseau. Une page de la machine ouverte
// (relevé complet) gagne.
func (h *Hub) Reseau(machine int64) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.machines[machine]
	if e == nil || len(e.abonnes) == 0 {
		return false
	}
	for a := range e.abonnes {
		if !a.reseau {
			return false
		}
	}
	return true
}

// Desabonner : la page est fermée ou cachée. La demande n'est plus
// prolongée : l'agent s'arrête au plus tard 30 s après.
func (h *Hub) Desabonner(a *Abonne) {
	h.mu.Lock()
	defer h.mu.Unlock()
	machines := a.machines
	if !a.reseau {
		machines = []int64{a.machine}
	}
	parti := false
	for _, m := range machines {
		if e := h.machines[m]; e != nil {
			if _, ok := e.abonnes[a]; ok {
				delete(e.abonnes, a)
				parti = true
			}
		}
	}
	if parti {
		h.nbAbonnes-- // une page = une place, même pour 20 machines
	}
}

// Reste : secondes de direct restantes pour la machine (0 : pas de direct).
func (h *Hub) Reste(machine int64) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.resteSousVerrou(machine)
}

// resteSousVerrou : comme Reste, appelé sous verrou.
//
// Tant qu'une page regarde, la demande reste posée (Garde au moins), même
// sans relevé reçu : SPEC § 183 (retour du 10/12, « la vue en direct ne
// marche plus »). Avant, la demande ne durait que 30 s après l'ouverture
// de la page si aucun relevé n'arrivait ; un agent qui ne pouvait pas
// répondre tout de suite (serveur redémarré : il attend jusqu'à 6 min avant
// de redemander sa configuration) revenait trop tard, et la page restait
// sur « connexion à l'agent… » jusqu'à son rechargement.
func (h *Hub) resteSousVerrou(machine int64) int {
	e := h.machines[machine]
	if e == nil {
		return 0
	}
	if len(e.abonnes) > 0 && e.expire.Before(h.maintenant().Add(Garde)) {
		return int(Garde / time.Second)
	}
	r := e.expire.Sub(h.maintenant())
	if r <= 0 {
		return 0
	}
	return int((r + time.Second - 1) / time.Second)
}

// Signal : canal fermé quand une page commence à regarder la machine
// (réveille la demande de configuration gardée ouverte de son agent).
func (h *Hub) Signal(machine int64) <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.etatDe(machine).signal
}

// Recevoir : un relevé de l'agent (déjà validé). Renvoie les secondes de
// direct restantes (0 : l'agent s'arrête). Un relevé reçu sans demande
// en cours est ignoré.
func (h *Hub) Recevoir(machine int64, d protocole.Direct) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.maintenant()
	e := h.machines[machine]
	if e == nil || (len(e.abonnes) == 0 && !e.expire.After(t)) {
		return 0
	}
	e.vu = t
	if len(e.abonnes) > 0 {
		e.expire = t.Add(Garde) // une page regarde encore : on prolonge
	}
	if len(e.points) >= Gardes {
		copy(e.points, e.points[1:])
		e.points = e.points[:Gardes-1]
	}
	e.points = append(e.points, d)
	for a := range e.abonnes {
		if a.reseau || d.Reseau {
			continue // page Bande passante (elle lit Dernier) ; relevé partiel : pas pour une page de machine
		}
		select {
		case a.C <- d:
		default: // page lente : ce relevé est perdu pour elle
		}
	}
	return h.resteSousVerrou(machine)
}

// NbAbonnes : pages ouvertes en direct (mesures, tests).
func (h *Hub) NbAbonnes() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.nbAbonnes
}
