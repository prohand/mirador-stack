// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/direct"
)

// Configuration en temps réel (demande du 12/11, SPEC § 22). L'agent
// n'ouvre aucun port : c'est lui qui garde une demande ouverte vers le
// serveur (GET de la configuration avec « X-Mirador-Attendre »). Le serveur
// ne répond que lorsque la configuration de la machine change, qu'une
// actualisation est demandée dans l'interface, ou au bout de l'attente
// (45 s au plus, sous le délai d'écriture du serveur et de nginx).
//
// Coût : une goroutine et une connexion TLS ouverte par machine (quelques
// dizaines de Ko), aucune requête en base pendant l'attente.

// AttenteMaxConfig : attente la plus longue accordée à un agent.
const AttenteMaxConfig = 45 * time.Second

// signalConfig : canal fermé (puis remplacé) à chaque changement.
var signalConfig = struct {
	mu sync.Mutex
	ch chan struct{}
}{ch: make(chan struct{})}

// SignalerConfig réveille tous les agents en attente : ils recalculent leur
// configuration et reçoivent la nouvelle si elle les concerne.
func SignalerConfig() {
	signalConfig.mu.Lock()
	close(signalConfig.ch)
	signalConfig.ch = make(chan struct{})
	signalConfig.mu.Unlock()
}

// signauxMachine : un canal par machine en attente (SPEC § 141) : les
// demandes qui ne concernent qu'une machine (Actualiser, Vérifier, essai
// d'une sonde) ne réveillent plus tout le parc (500 agents qui relisent
// leur configuration d'un coup pour un clic).
var signauxMachine = struct {
	mu sync.Mutex
	m  map[int64]chan struct{}
}{m: map[int64]chan struct{}{}}

// SignalerMachine réveille seulement l'agent de cette machine.
func SignalerMachine(machine int64) {
	signauxMachine.mu.Lock()
	if ch, ok := signauxMachine.m[machine]; ok {
		close(ch)
		delete(signauxMachine.m, machine)
	}
	signauxMachine.mu.Unlock()
}

func attenteSignalMachine(machine int64) <-chan struct{} {
	signauxMachine.mu.Lock()
	defer signauxMachine.mu.Unlock()
	ch, ok := signauxMachine.m[machine]
	if !ok {
		ch = make(chan struct{})
		signauxMachine.m[machine] = ch
	}
	return ch
}

func attenteSignal() <-chan struct{} {
	signalConfig.mu.Lock()
	defer signalConfig.mu.Unlock()
	return signalConfig.ch
}

// actualisations : machine → numéro de la dernière demande « Actualiser »
// (horodatage en nanosecondes). En mémoire : perdu au redémarrage du
// serveur, sans conséquence (l'agent relit tout de même sa configuration).
var actualisations = struct {
	mu sync.Mutex
	m  map[int64]int64
}{m: map[int64]int64{}}

// DemanderActualisation : bouton « Actualiser » d'une machine. L'agent relit
// sa configuration et relance l'assistant root, dans la seconde s'il est
// en attente.
func DemanderActualisation(machine int64, maintenant time.Time) {
	actualisations.mu.Lock()
	actualisations.m[machine] = maintenant.UnixNano()
	actualisations.mu.Unlock()
	SignalerMachine(machine)
}

func actualisationDe(machine int64) int64 {
	actualisations.mu.Lock()
	defer actualisations.mu.Unlock()
	return actualisations.m[machine]
}

// verifications : machine → dernière demande « Vérifier maintenant »
// (SPEC § 127). En mémoire, comme les actualisations. Depuis le § 184 :
// accusé de l'agent (il a pris la demande) et réception du relevé qui suit,
// pour réévaluer les alertes dès son arrivée (et non plus 6 s après).
type verification struct {
	demande int64 // horodatage en nanosecondes : numéro de la demande
	accuse  bool  // l'agent a renvoyé ce numéro (EnteteVerifie)
	recu    int64 // réception du relevé qui suit l'accusé (ns), 0 sinon
}

var verifications = struct {
	mu sync.Mutex
	m  map[int64]verification
	// attendus : machine → heure (ns) d'un événement Docker reçu (SPEC
	// § 185) ; le lot de métriques suivant fait réévaluer les alertes.
	attendus map[int64]int64
}{m: map[int64]verification{}, attendus: map[int64]int64{}}

// AttendreReleve : un conteneur vient de changer (événement de l'agent) ;
// l'agent envoie un relevé Docker tout de suite et les alertes seront
// réévaluées dès son arrivée. Mémoire bornée : 10 000 machines au plus
// (au-delà, la table est vidée : on retombe sur le rythme des règles).
func AttendreReleve(machine int64, t time.Time) {
	verifications.mu.Lock()
	defer verifications.mu.Unlock()
	if len(verifications.attendus) >= 10_000 {
		clear(verifications.attendus)
	}
	verifications.attendus[machine] = t.UnixNano()
}

// DemanderVerification : bouton « Vérifier maintenant ». L'agent (s'il sait
// le faire, CapaciteVerifier) fait un relevé complet et relance l'assistant
// root, dans la seconde s'il est en attente. Rien n'est lancé sur la machine.
func DemanderVerification(machine int64, maintenant time.Time) {
	verifications.mu.Lock()
	verifications.m[machine] = verification{demande: maintenant.UnixNano()}
	verifications.mu.Unlock()
	SignalerMachine(machine)
}

// VerificationDe : heure de la dernière demande « Vérifier maintenant » de
// la machine (zéro si aucune depuis le démarrage du serveur).
func VerificationDe(machine int64) time.Time {
	if n := verificationDe(machine); n > 0 {
		return time.Unix(0, n)
	}
	return time.Time{}
}

// ReleveVerifDe : réception du relevé fait pour la dernière demande (zéro
// tant qu'il n'est pas arrivé).
func ReleveVerifDe(machine int64) time.Time {
	verifications.mu.Lock()
	defer verifications.mu.Unlock()
	if n := verifications.m[machine].recu; n > 0 {
		return time.Unix(0, n)
	}
	return time.Time{}
}

// OublierVerification : efface la demande d'une machine (tests : la table
// est commune à tout le paquet).
func OublierVerification(machine int64) {
	verifications.mu.Lock()
	delete(verifications.m, machine)
	delete(verifications.attendus, machine)
	verifications.mu.Unlock()
}

// OublierDemandes : efface tout ce qui attend d'être pris (actualisations,
// vérifications, essais, chemins réseau). Pour les tests : ces tables sont
// communes à tout le paquet, et chaque test repart des mêmes numéros de
// machine ; une demande laissée par l'un réveillait la machine d'un autre
// (SPEC § 392).
func OublierDemandes() {
	actualisations.mu.Lock()
	clear(actualisations.m)
	actualisations.mu.Unlock()
	verifications.mu.Lock()
	clear(verifications.m)
	clear(verifications.attendus)
	verifications.mu.Unlock()
	demandesEssai.mu.Lock()
	clear(demandesEssai.m)
	demandesEssai.mu.Unlock()
	for {
		select {
		case <-essaisServeur:
		case <-tracesServeur:
		default:
			return
		}
	}
}

func verificationDe(machine int64) int64 {
	verifications.mu.Lock()
	defer verifications.mu.Unlock()
	return verifications.m[machine].demande
}

// noterAccuse : l'agent a renvoyé le numéro de la demande (il a lancé son
// relevé complet). Les métriques reçues AVANT ne comptent pas : c'était un
// envoi déjà en route.
func noterAccuse(machine, vu int64) {
	verifications.mu.Lock()
	defer verifications.mu.Unlock()
	if v, ok := verifications.m[machine]; ok && vu >= v.demande && v.demande > 0 && !v.accuse {
		v.accuse = true
		verifications.m[machine] = v
	}
}

// MetriquesRecues : appelée par l'ingestion à chaque lot de métriques
// rangé. Vrai pour le premier lot qui suit l'accusé d'une demande récente
// (moins d'une minute) : l'appelant réévalue alors les alertes tout de
// suite. Coût : une table en mémoire lue sous verrou, rien d'écrit.
func MetriquesRecues(machine int64, t time.Time) bool {
	verifications.mu.Lock()
	defer verifications.mu.Unlock()
	// Conteneur vu en direct (SPEC § 185) : relevé attendu depuis moins
	// d'une minute.
	attendu := false
	if a, ok := verifications.attendus[machine]; ok {
		delete(verifications.attendus, machine)
		attendu = t.UnixNano()-a <= int64(time.Minute)
	}
	v, ok := verifications.m[machine]
	if !ok || !v.accuse || v.recu > 0 || t.UnixNano()-v.demande > int64(time.Minute) {
		return attendu
	}
	v.recu = t.UnixNano()
	verifications.m[machine] = v
	return true
}

// lireAttente : durée demandée par l'agent (0 = réponse immédiate).
func lireAttente(v string) time.Duration {
	s, err := strconv.Atoi(v)
	if err != nil || s <= 0 {
		return 0
	}
	return min(time.Duration(s)*time.Second, AttenteMaxConfig)
}

// recevoirDirect : un relevé « en direct » de l'agent (SPEC § 97). La
// réponse donne les secondes restantes (0 : l'agent s'arrête). Aucun relevé
// n'est accepté sans page qui regarde la machine.
func (f *Flotte) recevoirDirect(w http.ResponseWriter, r *http.Request) {
	m, liberer, ok := f.opt.Ingestion.AccueillirLeger(w, r)
	if !ok {
		return
	}
	defer liberer()
	if f.opt.Direct == nil {
		w.Header().Set(protocole.EnteteDirect, "0")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var d protocole.Direct
	// Page Requêtes (SPEC § 219.16) : 200 lignes, relevé plus gros permis.
	// Aussi pendant la seconde qui suit sa fermeture (relevé fait avec le
	// filtre) : tant qu'une page Trafic web regarde.
	mode := f.opt.Direct.Mode(m.ID)
	limite := protocole.TailleMaxDirectWeb // assez aussi pour 200 conteneurs (SPEC § 526)
	if strings.Contains(mode, protocole.DirectModeWeb) {
		limite = protocole.TailleMaxDirectRequetes
	}
	if protocole.LireModeConteneurs(mode) {
		limite += protocole.TailleMaxDirectConteneurs
	}
	if err := lireJSONTaille(r, &d, limite); err != nil {
		erreur(w, http.StatusBadRequest, "relevé illisible")
		return
	}
	if d.Web == nil && d.Conteneurs == nil && r.ContentLength > protocole.TailleMaxDirect {
		erreur(w, http.StatusBadRequest, "relevé trop gros")
		return
	}
	if err := d.Valider(); err != nil {
		erreur(w, http.StatusBadRequest, "relevé invalide")
		return
	}
	maintenant := f.opt.Maintenant().UnixMilli()
	if d.Web != nil && !strings.Contains(mode, protocole.DirectModeWeb) {
		d.Web = nil // aucune page Trafic web ne regarde : rien n'est gardé
	}
	if !protocole.LireModeConteneurs(mode) {
		d.Conteneurs = nil
	}
	if d.Web != nil && d.T > 0 {
		// Lignes du défilé : heure de l'agent remise à l'heure du serveur
		// (même décalage que le relevé).
		for i := range d.Web.Lignes {
			d.Web.Lignes[i].T += maintenant - d.T
		}
	}
	d.T = maintenant // heure du serveur : les courbes ne dépendent pas de l'horloge de l'agent
	w.Header().Set(protocole.EnteteDirect, strconv.Itoa(f.opt.Direct.Recevoir(m.ID, d)))
	ecrireModeDirect(w, f.opt.Direct, m.ID)
	w.WriteHeader(http.StatusNoContent)
}

// ecrireModeDirect : « réseau seulement » quand seule la page Bande passante
// regarde la machine (demande du 30/11) ; sinon rien (relevé complet, comme
// avant). Un ancien agent ignore l'en-tête : son relevé complet est accepté.
func ecrireModeDirect(w http.ResponseWriter, h *direct.Hub, machine int64) {
	w.Header().Set(protocole.EnteteWebOrigine, "1") // toujours : ce que ce serveur comprend (SPEC § 599)
	if m := h.Mode(machine); m != "" {              // réseau, trafic web (SPEC § 219, lot 2)
		w.Header().Set(protocole.EnteteDirectMode, m)
		if f := h.Filtre(machine); f != "" && strings.Contains(m, protocole.DirectModeRequetes) {
			w.Header().Set(protocole.EnteteDirectFiltre, f) // page Requêtes (SPEC § 219.16)
		}
	}
}
