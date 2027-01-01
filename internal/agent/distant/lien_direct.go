// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"time"

	"mirador-stack/internal/agent/direct"
	"mirador-stack/internal/agent/envoi"
	"mirador-stack/internal/protocole"
)

// Direct (SPEC § 97) : tant que le serveur le demande (une page regarde la
// machine), un relevé par seconde. Chaque réponse redonne les secondes
// restantes ; 0, une erreur de forme ou 3 échecs d'affilée : arrêt. Bornes
// de sécurité côté agent : 16 min au plus d'affilée (le serveur coupe à 15),
// jamais plus d'un relevé par seconde.
const (
	rythmeDirect = time.Second
	maxDirect    = 16 * time.Minute
)

func (l *Lien) boucleDirect(ctx context.Context) {
	defer l.enDirect.Store(false)
	if l.Web != nil {
		defer l.Web(false) // fin du direct : la capture du trafic web s'arrête
	}
	if l.Conteneurs != nil {
		defer l.Conteneurs(false)
	}
	if l.FiltreWeb != nil {
		defer l.FiltreWeb(nil)
	}
	complet, reseau := l.releveDirect, l.releveReseau
	if complet == nil || reseau == nil {
		r := l.Direct
		if r == nil {
			r = direct.Nouveau()
		}
		if complet == nil {
			complet = r.Relever
		}
		if reseau == nil {
			reseau = r.ReleverReseau
		}
	}
	// Mode « réseau seulement » (page Bande passante, demande du 30/11) :
	// seul /proc/net/dev est lu. Le serveur peut changer de mode à chaque
	// réponse (une page de la machine s'ouvre : relevé complet). Au passage
	// au relevé complet, la seconde en cours n'envoie que le réseau et sert
	// de point de départ au CPU, aux disques et aux processus : sans lui, la
	// première valeur serait 0 (ou une moyenne sur une longue durée).
	pret := false // compteurs du relevé complet à jour (relevé complet à la seconde précédente)
	maintenant := time.Now()
	if l.directReseau.Load() {
		reseau(maintenant) // compteurs de départ : le premier envoi a déjà des débits
	} else {
		complet(maintenant)
		pret = true
	}
	debut := time.Now()
	t := time.NewTicker(rythmeDirect)
	defer t.Stop()
	echecs := 0
	var renouv envoi.Renouveleur
	l.Journal.Debug("direct : début")
	for time.Since(debut) < maxDirect {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		maintenant = time.Now()
		var d protocole.Direct
		switch {
		case l.directReseau.Load():
			d, pret = reseau(maintenant), false
		case !pret:
			d = reseau(maintenant)
			complet(maintenant) // point de départ, pas envoyé
			pret = true
		default:
			d = complet(maintenant)
		}
		// Trafic web (lot 2) : seulement si une page Trafic web regarde ;
		// sinon la capture est arrêtée (rien n'est noté par requête).
		taille := protocole.TailleMaxDirect
		if l.Web != nil {
			if l.directWeb.Load() {
				// Page Requêtes (SPEC § 219.16) : filtre pris pour la
				// seconde suivante ; relevé plus gros permis (200 lignes).
				f := l.directFiltre.Load()
				if l.FiltreWeb != nil {
					l.FiltreWeb(f)
				}
				d.Web = l.Web(true)
				if d.Web != nil && !l.webOrigine.Load() {
					protocole.SansOrigine(d.Web.Lignes)
				}
				taille = protocole.TailleMaxDirectWeb
				if f != nil || (d.Web != nil && d.Web.Requetes) {
					taille = protocole.TailleMaxDirectRequetes
				}
			} else {
				l.Web(false)
			}
		}
		if l.Conteneurs != nil {
			if d.Conteneurs = l.Conteneurs(l.directConteneurs.Load()); d.Conteneurs != nil {
				taille += protocole.TailleMaxDirectConteneurs
			}
		}
		corps, err := json.Marshal(d)
		// Trop gros (ne devrait pas arriver : pire cas mesuré 24 Ko pour 50
		// lignes) : moitié moins de lignes, puis la seconde part sans le
		// détail du trafic web plutôt que d'arrêter le direct.
		for err == nil && len(corps) > taille && d.Web != nil && len(d.Web.Lignes) > 10 {
			d.Web.Lignes = d.Web.Lignes[:len(d.Web.Lignes)/2]
			corps, err = json.Marshal(d)
		}
		if err == nil && len(corps) > taille && d.Web != nil {
			d.Web = &protocole.DirectWeb{Vues: d.Web.Vues, Sites: d.Web.Sites, SansDetail: d.Web.SansDetail, SansAdresses: d.Web.SansAdresses}
			corps, err = json.Marshal(d)
		}
		if err != nil || len(corps) > taille {
			return
		}
		ctxReq, annuler := context.WithTimeout(ctx, 5*time.Second)
		resp, _, err := l.requete(ctxReq, http.MethodPost, protocole.CheminDirect, corps,
			map[string]string{"Content-Type": "application/json"}, 1<<10)
		annuler()
		if renouv.Noter(l.Client, err) {
			l.Journal.Info("direct : serveur sans réponse, connexion renouvelée")
		}
		if err != nil || resp.StatusCode/100 != 2 {
			if err == nil {
				l.webOrigine.Store(false) // serveur remis à une ancienne version : il refuse ces champs
			}
			if echecs++; echecs >= 3 {
				// Retour du 25/11 : l'arrêt passait inaperçu (page bloquée
				// sur « connexion à l'agent… »).
				raison := "délai dépassé"
				if err == nil {
					raison = "HTTP " + strconv.Itoa(resp.StatusCode)
				} else if !envoi.DelaiDepasse(err) {
					raison = err.Error()
				}
				l.Journal.Warn("direct arrêté après 3 échecs d'affilée", "raison", raison)
				return
			}
			continue
		}
		echecs = 0
		reste, err := strconv.Atoi(resp.Header.Get(protocole.EnteteDirect))
		// modeReseau : nom distinct de la fonction « reseau » du début
		// (revue du 16/12 : l'une masquait l'autre dans la boucle).
		modeReseau, modeWeb := protocole.LireModeDirect(resp.Header.Get(protocole.EnteteDirectMode))
		l.directReseau.Store(modeReseau)
		l.directWeb.Store(modeWeb)
		l.directConteneurs.Store(protocole.LireModeConteneurs(resp.Header.Get(protocole.EnteteDirectMode)))
		l.directFiltre.Store(filtreRequetes(resp.Header))
		l.webOrigine.Store(resp.Header.Get(protocole.EnteteWebOrigine) == "1")
		if err != nil || reste <= 0 {
			l.Journal.Debug("direct : fin")
			return
		}
	}
}

// filtreRequetes : filtre de la page Requêtes d'après la réponse du serveur
// (nil : pas de page Requêtes).
func filtreRequetes(h http.Header) *protocole.FiltreDirect {
	if !protocole.LireModeRequetes(h.Get(protocole.EnteteDirectMode)) {
		return nil
	}
	f := protocole.LireEnteteFiltre(h.Get(protocole.EnteteDirectFiltre))
	return &f
}

// Signaler : une panne vue par l'agent (SPEC § 98) est envoyée au serveur,
// qui la note et évalue les alertes tout de suite. Serveur trop ancien
// (404) : plus rien n'est envoyé jusqu'au prochain démarrage.
func (l *Lien) Signaler(ctx context.Context, e protocole.EvenementAgent) {
	if l.sansEvenements.Load() {
		return
	}
	// Débit borné : une requête par événement, et un événement vient d'un
	// signal D-Bus ou d'une ligne de journal ; une rafale (vraie ou
	// fabriquée) ne doit pas inonder le serveur. Les pannes restent vues
	// par le relevé suivant (états systemd, compteurs).
	seau := &l.debitEvenements
	if e.Type == protocole.EvenementDockerEtat {
		seau = &l.debitEtats
	}
	ok, jetes := seau.prendre(time.Now())
	if !ok {
		return
	}
	if jetes > 0 && seau == &l.debitEvenements { // changements de conteneurs perdus : sans gravité, relevés ensuite
		l.Journal.Warn("trop de pannes vues d'affilée : événements non envoyés au serveur", "nombre", jetes)
	}
	corps, err := json.Marshal(e)
	if err != nil {
		return
	}
	go func() {
		ctxReq, annuler := context.WithTimeout(ctx, 10*time.Second)
		defer annuler()
		resp, _, err := l.requete(ctxReq, http.MethodPost, protocole.CheminEvenement, corps,
			map[string]string{"Content-Type": "application/json"}, 1<<10)
		switch {
		case err != nil:
			l.Journal.Warn("panne non signalée au serveur", "erreur", err)
		case resp.StatusCode == http.StatusNotFound:
			l.sansEvenements.Store(true)
		case resp.StatusCode == http.StatusBadRequest && (e.Type == protocole.EvenementDocker || e.Type == protocole.EvenementDockerEtat):
			// Serveur d'avant le 10/12 : il ne connaît pas les événements
			// Docker (SPEC § 185) ; le relevé envoyé suffit.
			l.Journal.Debug("événement Docker refusé : serveur à mettre à jour", "objet", e.Objet)
		case resp.StatusCode/100 != 2:
			l.Journal.Warn("panne non signalée au serveur", "statut", resp.StatusCode)
		}
	}()
}

// Débit des événements envoyés au serveur (SPEC § 181 (revue du 10/12)) :
// 20 d'affilée au plus, puis un toutes les 3 s (20 par minute).
const (
	rafaleEvenements    = 20
	intervalleEvenement = 3 * time.Second
)

// seauEvenements : seau à jetons des événements (valeur zéro : plein).
type seauEvenements struct {
	mu       sync.Mutex
	pret     bool      // jetons initialisés
	jetons   float64   // événements encore permis tout de suite
	derniere time.Time // dernière recharge
	jetes    int       // événements refusés depuis le dernier accepté
}

// prendre : vrai si l'événement peut partir ; jetes : nombre d'événements
// refusés juste avant celui-ci (à journaliser une fois).
func (s *seauEvenements) prendre(maintenant time.Time) (ok bool, jetes int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.pret {
		s.pret, s.jetons, s.derniere = true, rafaleEvenements, maintenant
	}
	if ecoule := maintenant.Sub(s.derniere); ecoule > 0 {
		s.jetons = min(rafaleEvenements, s.jetons+ecoule.Seconds()/intervalleEvenement.Seconds())
		s.derniere = maintenant
	}
	if s.jetons < 1 {
		s.jetes++
		return false, 0
	}
	s.jetons--
	jetes, s.jetes = s.jetes, 0
	return true, jetes
}
