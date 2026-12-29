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
//
// Page « Requêtes » du trafic web (SPEC § 219.16) : comme la page Trafic
// web, avec un filtre (AbonnerRequetes). L'agent reçoit le mode
// « requetes » et le filtre (Filtre) : il n'envoie que les lignes qui le
// passent, 200 par seconde au plus.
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
	machines []int64 // page Bande passante ou Trafic web
	reseau   bool
	web      bool // page Trafic web (lot 2 du § 219) : elle lit WebDepuis
	requetes bool // page Requêtes (§ 219.16) : web aussi, avec un filtre
	filtre   string
	// conteneurs : page Conteneurs (SPEC § 526) : elle lit Conteneurs.
	conteneurs bool
}

// plusieurs : page qui regarde plusieurs machines (Bande passante, Trafic web).
func (a *Abonne) plusieurs() bool { return a.reseau || a.web || a.conteneurs }

// GardesWeb : relevés web gardés par machine (60 s à une seconde : la
// courbe de la page). DetailWeb : les plus récents gardent aussi leur
// détail (lignes du défilé, classements) ; plus vieux, seuls les compteurs
// des sites restent. Mesure du 14/12, pire cas (20 machines, relevés
// pleins) : 73 Mo avec 120 relevés complets ; voir PROGRES.
const (
	GardesWeb = 60
	DetailWeb = 10
)

// PointWeb : trafic web d'une seconde reçu d'une machine (heure du serveur).
type PointWeb struct {
	T   int64 // ms
	Web *protocole.DirectWeb
}

// MaxMachinesReseau : machines regardées au plus par une page Bande passante.
const MaxMachinesReseau = 20

type etat struct {
	expire time.Time
	points []protocole.Direct // du plus ancien au plus récent
	web    []PointWeb         // trafic web (page Trafic web), du plus ancien au plus récent
	// Dernier relevé des conteneurs seulement : la page n'a pas de courbe.
	conteneurs   []protocole.ConteneurDirect
	conteneursLe int64 // ms
	abonnes      map[*Abonne]struct{}
	signal       chan struct{} // fermé pour réveiller l'agent
	vu           time.Time     // dernier relevé ou dernier abonnement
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
		case (e.points != nil || e.conteneurs != nil) && t.Sub(e.expire) > oubli:
			e.points, e.web, e.conteneurs = nil, nil, nil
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
	return h.abonnerPlusieurs(machines, &Abonne{reseau: true})
}

// AbonnerWeb : la page Trafic web (SPEC § 219, lot 2) commence à regarder
// ces machines (20 au plus) : leurs agents ajoutent le trafic web de la
// seconde à un relevé « réseau seulement » (rien de plus lu sur la machine).
func (h *Hub) AbonnerWeb(machines []int64) (*Abonne, bool) {
	return h.abonnerPlusieurs(machines, &Abonne{web: true})
}

// AbonnerRequetes : la page Requêtes (SPEC § 219.16) commence à regarder
// ces machines (20 au plus) avec ce filtre (texte de protocole.FiltreDirect).
func (h *Hub) AbonnerRequetes(machines []int64, filtre string) (*Abonne, bool) {
	return h.abonnerPlusieurs(machines, &Abonne{web: true, requetes: true, filtre: filtre})
}

// AbonnerConteneurs : la page Conteneurs commence à regarder ces machines (20
// au plus) : leurs agents ajoutent leurs conteneurs au relevé « réseau
// seulement ».
func (h *Hub) AbonnerConteneurs(machines []int64) (*Abonne, bool) {
	return h.abonnerPlusieurs(machines, &Abonne{conteneurs: true})
}

// Conteneurs : dernier relevé de la machine et son heure (serveur, ms). Ne
// pas modifier.
func (h *Hub) Conteneurs(machine int64) ([]protocole.ConteneurDirect, int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if e := h.machines[machine]; e != nil {
		return e.conteneurs, e.conteneursLe
	}
	return nil, 0
}

func (h *Hub) abonnerPlusieurs(machines []int64, a *Abonne) (*Abonne, bool) {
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
	a.machines, a.reseau = ids, !a.web && !a.conteneurs
	for _, m := range ids {
		e := h.etatDe(m)
		e.abonnes[a] = struct{}{}
		h.reveiller(e, t)
	}
	h.nbAbonnes++
	return a, true
}

// compteursSeuls : copie d'un relevé web sans son détail (lignes,
// classements) : les sites restent pour la courbe et les totaux.
func compteursSeuls(w *protocole.DirectWeb) *protocole.DirectWeb {
	return &protocole.DirectWeb{Vues: w.Vues, Sites: w.Sites, SansDetail: w.SansDetail, SansAdresses: w.SansAdresses}
}

// WebDepuis : trafic web reçu de la machine après depuis (heure du serveur,
// ms), du plus ancien au plus récent.
func (h *Hub) WebDepuis(machine int64, depuis int64) []PointWeb {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.machines[machine]
	if e == nil {
		return nil
	}
	var out []PointWeb
	for _, p := range e.web {
		if p.T > depuis {
			out = append(out, p)
		}
	}
	return out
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
	return h.Mode(machine) == protocole.DirectModeReseau
}

// Mode : valeur de l'en-tête EnteteDirectMode pour l'agent de la machine
// ("" : relevé complet, comme avant). Page de la machine : complet ; page
// Bande passante : réseau ; page Trafic web : web (avec le réseau, ou avec
// le relevé complet si une page de la machine regarde aussi).
func (h *Hub) Mode(machine int64) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.machines[machine]
	if e == nil || len(e.abonnes) == 0 {
		return ""
	}
	complet, reseau, web, requetes, conteneurs := false, false, false, "", ""
	for a := range e.abonnes {
		switch {
		case a.web:
			web = true
			if a.requetes {
				requetes = "," + protocole.DirectModeRequetes
			}
		case a.reseau:
			reseau = true
		case a.conteneurs:
			conteneurs = "," + protocole.DirectModeConteneurs
		default:
			complet = true
		}
	}
	switch {
	case complet && web:
		return protocole.DirectModeComplet + "," + protocole.DirectModeWeb + requetes + conteneurs
	case complet && conteneurs != "":
		return protocole.DirectModeComplet + conteneurs
	case complet:
		return ""
	case reseau && web:
		return protocole.DirectModeReseau + "," + protocole.DirectModeWeb + requetes + conteneurs
	case web:
		return protocole.DirectModeWeb + requetes + conteneurs
	}
	return protocole.DirectModeReseau + conteneurs
}

// Filtre : filtre à donner à l'agent de la machine (en-tête
// EnteteDirectFiltre) : celui des pages Requêtes qui la regardent s'il est
// le même pour toutes ; sinon "" (toutes les lignes : chaque page filtre
// de son côté).
func (h *Hub) Filtre(machine int64) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.machines[machine]
	if e == nil {
		return ""
	}
	f, vu := "", false
	for a := range e.abonnes {
		if !a.requetes {
			continue
		}
		if vu && a.filtre != f {
			return ""
		}
		f, vu = a.filtre, true
	}
	return f
}

// Desabonner : la page est fermée ou cachée. La demande n'est plus
// prolongée : l'agent s'arrête au plus tard 30 s après.
func (h *Hub) Desabonner(a *Abonne) {
	h.mu.Lock()
	defer h.mu.Unlock()
	machines := a.machines
	if !a.plusieurs() {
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
	// Trafic web : gardé à part (60 s), jamais envoyé aux pages des machines.
	if d.Web != nil {
		if len(e.web) >= GardesWeb {
			copy(e.web, e.web[1:])
			e.web = e.web[:GardesWeb-1]
		}
		e.web = append(e.web, PointWeb{T: d.T, Web: d.Web})
		d.Web = nil
		// Le relevé qui sort des DetailWeb derniers perd son détail. Copie
		// sans le détail (jamais modifié en place : le flux d'une page peut
		// le lire en ce moment, hors du verrou).
		// Chaque relevé passe une seule fois à cette place.
		if i := len(e.web) - 1 - DetailWeb; i >= 0 {
			e.web[i].Web = compteursSeuls(e.web[i].Web)
		}
	}
	if d.Conteneurs != nil {
		e.conteneurs, e.conteneursLe, d.Conteneurs = d.Conteneurs, d.T, nil
	}
	if len(e.points) >= Gardes {
		copy(e.points, e.points[1:])
		e.points = e.points[:Gardes-1]
	}
	e.points = append(e.points, d)
	for a := range e.abonnes {
		if a.plusieurs() || d.Reseau {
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
