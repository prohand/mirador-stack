// SPDX-License-Identifier: GPL-3.0-or-later

package veille

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"mirador-stack/internal/agent/collect"
	"mirador-stack/internal/protocole"
)

// Conteneurs Docker vus en direct (SPEC § 185, demande du 10/12) : l'agent
// suit le flux des événements de Docker (GET /events, par le proxy en
// lecture seule, comme les logs des conteneurs). Un conteneur qui s'arrête,
// démarre, est tué faute de mémoire ou change d'état de santé déclenche
// tout de suite un relevé (Docker compris) et prévient le serveur, qui
// réévalue les alertes dès que ce relevé arrive. Sans cela, il fallait
// attendre le relevé Docker suivant (60 s) puis l'évaluation de la règle.
//
// Coût : une connexion gardée ouverte (rien ne passe tant qu'aucun conteneur
// ne change), une goroutine, quelques octets par événement. Seules les
// requêtes GET /events sont envoyées ; seuls le nom du conteneur et son
// code de sortie sont lus (les étiquettes reçues sont ignorées).

// filtreEvenements : seulement les conteneurs, et seulement ces actions
// (Docker filtre de son côté : rien d'autre ne passe sur la connexion).
// « kill » : arrêt demandé (docker stop, docker rm -f, compose down…),
// jamais signalé seul ; il fait passer l'arrêt qui suit pour normal.
const filtreEvenements = `{"type":["container"],"event":["start","die","kill","oom","health_status"]}`

const (
	// changementsParMinute : par conteneur ; un conteneur qui redémarre en
	// boucle n'envoie pas plus de 6 événements par minute.
	changementsParMinute = 6
	// delaiArretDemande : un arrêt dans les 30 s qui suivent un « kill »
	// est un arrêt demandé (docker stop attend 10 s avant de tuer).
	delaiArretDemande = 30 * time.Second
	// maxConteneurs : borne mémoire de l'état gardé par conteneur.
	maxConteneurs = 1000
)

// etatConteneur : dernier changement signalé d'un conteneur.
type etatConteneur struct {
	action string    // dernière action signalée
	minute int64     // minute en cours (secondes Unix / 60)
	n      int       // changements signalés dans la minute
	kill   time.Time // dernier arrêt demandé
}

var (
	// repriseDocker : premier délai avant de rouvrir le flux après une
	// erreur, doublé à chaque échec jusqu'à repriseDockerMax.
	repriseDocker    = 5 * time.Second
	repriseDockerMax = 5 * time.Minute
	// repriseRefus : relais qui refuse /events (installé avant le 10/12) :
	// nouvel essai toutes les 30 min, sans insister.
	repriseRefus = 30 * time.Minute
)

// repriseMaxDocker : événements passés redemandés au plus après une panne.
const repriseMaxDocker = 15 * time.Minute

// reConteneur : nom de conteneur Docker (comme Docker les accepte).
var reConteneur = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

// evenementDocker : champs lus d'un événement (le reste est ignoré).
type evenementDocker struct {
	Type   string `json:"Type"`
	Action string `json:"Action"`
	Actor  struct {
		Attributes struct {
			Nom      string `json:"name"`
			ExitCode string `json:"exitCode"`
		} `json:"Attributes"`
	} `json:"Actor"`
}

// errRefus : le relais a répondu 403 (chemin /events pas dans sa liste).
var errRefus = errors.New("refusé par le relais Docker (403)")

// ecouterDocker suit les événements jusqu'à l'arrêt de ctx ; le flux coupé
// (relais redémarré, 10 min sans événement) est rouvert à partir de l'heure
// de la coupure : rien n'est perdu entre-temps.
func (v *Veilleur) ecouterDocker(ctx context.Context) {
	base, transport, err := collect.TransportDocker(v.Docker)
	if err != nil {
		v.Journal.Warn("événements Docker non suivis", "erreur", err)
		return
	}
	transport.ResponseHeaderTimeout = 15 * time.Second
	client := &http.Client{Transport: transport} // pas de délai global : flux continu
	attente := repriseDocker
	var depuis int64 // secondes Unix ; 0 : à partir de maintenant
	refusDit := false
	for {
		ouvert := time.Now()
		suivi, err := v.fluxDocker(ctx, client, base, depuis)
		if ctx.Err() != nil {
			return
		}
		// Un essai raté ne fait pas avancer « depuis » : ce qui s'est passé
		// entre la coupure et le retour du relais était perdu (revue du 22/12,
		// SPEC § 285). repriseMaxDocker au plus : au-delà, c'est de l'histoire.
		if suivi || depuis == 0 || errors.Is(err, errRefus) {
			depuis = time.Now().Unix()
		}
		depuis = max(depuis, time.Now().Add(-repriseMaxDocker).Unix())
		switch {
		case errors.Is(err, errRefus):
			if !refusDit {
				v.Journal.Warn("événements Docker refusés par le relais : relancer le script d'installation de l'agent " +
					"pour voir les conteneurs tout de suite (sinon : au relevé suivant)")
				refusDit = true
			}
			attente = repriseRefus
		case time.Since(ouvert) > time.Minute:
			attente = repriseDocker // coupure après un long flux : normale
		default:
			v.Journal.Debug("flux des événements Docker interrompu", "erreur", err)
			attente = min(2*attente, repriseDockerMax)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(attente):
		}
	}
}

// fluxDocker ouvre GET /events et traite les événements jusqu'à la coupure.
// suivi : le flux a bien été ouvert.
func (v *Veilleur) fluxDocker(ctx context.Context, client *http.Client, base string, depuis int64) (suivi bool, err error) {
	q := url.Values{"filters": {filtreEvenements}}
	if depuis > 0 {
		q.Set("since", strconv.FormatInt(depuis, 10))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/events?"+q.Encode(), nil)
	if err != nil {
		return false, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusForbidden:
		return false, errRefus
	case resp.StatusCode != http.StatusOK:
		return false, fmt.Errorf("événements Docker : code %d", resp.StatusCode)
	}
	return true, v.lireEvenements(resp.Body)
}

// tailleMaxEvenement : un événement fait quelques centaines d'octets (plus
// les étiquettes du conteneur) ; une ligne plus longue est sautée.
const tailleMaxEvenement = 64 << 10

// lireEvenements : une ligne JSON par événement (format du flux Docker),
// tampon borné : la mémoire ne grandit pas, quoi que reçoive l'agent.
func (v *Veilleur) lireEvenements(r io.Reader) error {
	br := bufio.NewReaderSize(r, tailleMaxEvenement)
	trop := false // ligne trop longue en cours : sautée jusqu'à sa fin
	for {
		ligne, err := br.ReadSlice('\n')
		switch {
		case errors.Is(err, bufio.ErrBufferFull):
			trop = true
			continue
		case err != nil:
			return err
		case trop:
			trop = false
			continue
		}
		var e evenementDocker
		if json.Unmarshal(ligne, &e) == nil {
			v.traiterDocker(e, time.Now())
		}
	}
}

// conteneur : état gardé d'un conteneur (sous v.mu), créé au besoin.
func (v *Veilleur) conteneur(nom string) *etatConteneur {
	if v.conteneurs == nil || len(v.conteneurs) >= maxConteneurs {
		v.conteneurs = map[string]*etatConteneur{}
	}
	e := v.conteneurs[nom]
	if e == nil {
		e = &etatConteneur{}
		v.conteneurs[nom] = e
	}
	return e
}

// traiterDocker : un événement → panne, simple changement, ou rien.
// Signaler est appelé hors du verrou.
func (v *Veilleur) traiterDocker(e evenementDocker, t time.Time) {
	if ev, ok := v.deciderDocker(e, t); ok {
		v.Signaler(ev)
	}
}

// deciderDocker : l'événement à signaler (ok faux : rien), sous v.mu.
func (v *Veilleur) deciderDocker(e evenementDocker, t time.Time) (protocole.EvenementAgent, bool) {
	nom := e.Actor.Attributes.Nom
	if e.Type != "container" || !reConteneur.MatchString(nom) {
		return protocole.EvenementAgent{}, false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	c := v.conteneur(nom)
	typ, texte := protocole.EvenementDockerEtat, ""
	switch e.Action {
	case "kill":
		c.kill = t
		return protocole.EvenementAgent{}, false
	case "die":
		code := e.Actor.Attributes.ExitCode
		if _, err := strconv.Atoi(code); err != nil {
			code = "?"
		}
		texte = protocole.PrefixeDockerCode + code
		// Panne : arrêt avec un code non nul, sans arrêt demandé juste avant
		// (sinon : docker stop, compose down, recréation… courant).
		if code != "0" && (c.kill.IsZero() || t.Sub(c.kill) > delaiArretDemande) {
			typ = protocole.EvenementDocker
		}
		c.kill = time.Time{}
	case "oom":
		typ, texte = protocole.EvenementDocker, protocole.TexteDockerOOM
	case "health_status: unhealthy":
		typ, texte = protocole.EvenementDocker, protocole.TexteDockerMalade
	case "health_status: healthy":
		texte = protocole.TexteDockerSain
	case "start":
		texte = protocole.TexteDockerDemarre
	default:
		return protocole.EvenementAgent{}, false
	}
	// Seulement un changement (pas deux fois la même action d'affilée), 6
	// par minute et par conteneur au plus (conteneur qui redémarre en
	// boucle). Un conteneur arrêté puis relancé aussitôt est vu les deux fois.
	if m := t.Unix() / 60; m != c.minute {
		c.minute, c.n = m, 0
	}
	if c.action == e.Action || c.n >= changementsParMinute {
		return protocole.EvenementAgent{}, false
	}
	c.action = e.Action
	c.n++
	return protocole.EvenementAgent{Type: typ, Objet: nom, Texte: texte, Le: t.UnixMilli()}, true
}
