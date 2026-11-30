// SPDX-License-Identifier: GPL-3.0-or-later

package netflow

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"mirador-stack/internal/agent/envoi"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/version"
)

// Envoi des résumés au serveur (POST JSON sur protocole.CheminTrafic, token
// du collecteur), dans l'ordre, un à la fois.
//
// Petite file en mémoire (MaxFile résumés, ~25 Kio chacun au pire) : un
// serveur injoignable pendant 10 minutes ne fait rien perdre ; au-delà, le
// plus ancien est jeté et compté. Pas de tampon disque : une minute de
// bande passante perdue n'empêche rien d'autre de fonctionner.
//
//   - 2xx : envoyé ;
//   - 401, 403 (token refusé), 408, 409 (horloge), 429 (limite) : gardé et
//     réessayé, comme les autres envois du collecteur ;
//   - autre 4xx (résumé refusé, serveur sans cette adresse) : jeté et
//     compté, le renvoyer ne changerait rien ;
//   - 5xx, réseau : gardé et réessayé.

// Bornes de l'envoi.
const (
	MaxFile       = 10
	delaiRequete  = 15 * time.Second
	attenteMin    = 5 * time.Second
	attenteMax    = 2 * time.Minute
	rythmeMessage = time.Hour // au plus un message de refus par heure
)

// Expediteur : file et envoi des résumés.
type Expediteur struct {
	URL     string
	Token   string
	Entetes map[string]string // en-têtes en plus (empreinte de la machine)
	Client  *http.Client      // nil : transport HTTPS de l'agent
	Refus   *envoi.Refus      // token refusé, partagé avec les autres envois
	Journal *slog.Logger
	// AttenteMin : attente après un échec (0 : 5 s), doublée jusqu'à 2 min.
	AttenteMin time.Duration

	mu      sync.Mutex
	file    []protocole.TraficResume
	signal  chan struct{}
	dernier time.Time // dernier message de refus au journal

	Envoyes atomic.Uint64
	Echecs  atomic.Uint64 // essais en échec (résumé gardé)
	Rejetes atomic.Uint64 // refusés par le serveur (jetés)
	Perdus  atomic.Uint64 // jetés : file pleine
}

func (e *Expediteur) init() {
	if e.signal == nil {
		e.signal = make(chan struct{}, 1)
	}
}

// Ajouter met un résumé en file (jamais bloquant). File pleine : le plus
// ancien est jeté.
func (e *Expediteur) Ajouter(r protocole.TraficResume) {
	e.mu.Lock()
	e.init()
	if len(e.file) >= MaxFile {
		copy(e.file, e.file[1:])
		e.file = e.file[:len(e.file)-1]
		e.Perdus.Add(1)
	}
	e.file = append(e.file, r)
	signal := e.signal
	e.mu.Unlock()
	select {
	case signal <- struct{}{}:
	default:
	}
}

// EnFile : résumés en attente.
func (e *Expediteur) EnFile() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.file)
}

func (e *Expediteur) premier() (protocole.TraficResume, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.file) == 0 {
		return protocole.TraficResume{}, false
	}
	return e.file[0], true
}

// retirer : enlève le premier résumé (s'il est toujours celui envoyé).
func (e *Expediteur) retirer(r protocole.TraficResume) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.file) > 0 && e.file[0].Debut == r.Debut && e.file[0].Exportateur == r.Exportateur {
		e.file = e.file[1:]
	}
}

// Tourner envoie jusqu'à l'arrêt de ctx.
func (e *Expediteur) Tourner(ctx context.Context) {
	e.mu.Lock()
	e.init()
	signal := e.signal
	e.mu.Unlock()
	if e.Client == nil {
		e.Client = &http.Client{Timeout: delaiRequete, Transport: envoi.TransportServeur()}
	}
	if e.Journal == nil {
		e.Journal = slog.Default()
	}
	min0 := e.AttenteMin
	if min0 <= 0 {
		min0 = attenteMin
	}
	attente := min0
	var renouv envoi.Renouveleur
	for {
		r, ok := e.premier()
		if !ok {
			select {
			case <-ctx.Done():
				return
			case <-signal:
				continue
			}
		}
		garder, apres, err := e.envoyer(ctx, r)
		if renouv.Noter(e.Client, err) {
			e.Journal.Info("netflow : serveur sans réponse, connexion renouvelée")
		}
		switch {
		case err == nil:
			e.Envoyes.Add(1)
			e.retirer(r)
			attente = min0
			continue
		case !garder:
			e.Rejetes.Add(1)
			e.retirer(r)
			e.signaler("netflow : résumé refusé par le serveur, abandonné", err)
			continue
		case ctx.Err() != nil:
			return
		}
		e.Echecs.Add(1)
		pause := max(attente, apres)
		if e.Refus.Actif() {
			pause = max(pause, envoi.RythmeTokenRefuse)
		} else {
			e.signaler("netflow : envoi en échec, nouvel essai plus tard", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
		attente = min(attente*2, attenteMax)
	}
}

// signaler : un message au journal par heure au plus (un résumé par minute
// refusé ne remplit pas le journal).
func (e *Expediteur) signaler(msg string, err error) {
	e.mu.Lock()
	ecrire := e.dernier.IsZero() || time.Since(e.dernier) >= rythmeMessage
	if ecrire {
		e.dernier = time.Now()
	}
	e.mu.Unlock()
	if ecrire {
		e.Journal.Warn(msg, "url", e.URL, "erreur", err)
	}
}

// envoyer : un POST. garder : en cas d'erreur, le résumé doit être réessayé ;
// apres : attente demandée par le serveur (Retry-After).
func (e *Expediteur) envoyer(ctx context.Context, r protocole.TraficResume) (garder bool, apres time.Duration, err error) {
	// Contrôle local (mêmes règles que le serveur) : un résumé invalide ne
	// part pas, il serait refusé de toute façon.
	if err := r.Valider(); err != nil {
		return false, 0, err
	}
	corps, err := json.Marshal(&r)
	if err != nil {
		return false, 0, err
	}
	if len(corps) > protocole.MaxTaillePosteTrafic {
		return false, 0, fmt.Errorf("résumé trop gros (%d octets)", len(corps))
	}
	ctx, annuler := context.WithTimeout(ctx, delaiRequete)
	defer annuler()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.URL, bytes.NewReader(corps))
	if err != nil {
		return false, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+e.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "mirador-agent/"+version.Version)
	req.Header.Set(protocole.EnteteHeure, strconv.FormatInt(time.Now().UnixMilli(), 10))
	for k, v := range e.Entetes {
		req.Header.Set(k, v)
	}
	resp, err := e.Client.Do(req)
	if err != nil {
		return true, 0, err
	}
	defer resp.Body.Close()
	e.Refus.Noter(resp.StatusCode)
	extrait, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	code := resp.StatusCode
	if code >= 200 && code < 300 {
		return false, 0, nil
	}
	err = fmt.Errorf("HTTP %d : %s", code, bytes.TrimSpace(extrait))
	switch code {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusRequestTimeout, http.StatusConflict, http.StatusTooManyRequests:
		garder = true
	default:
		garder = code >= 500 || code < 400
	}
	if s, e := strconv.Atoi(resp.Header.Get("Retry-After")); e == nil && s > 0 {
		apres = min(time.Duration(s)*time.Second, 10*time.Minute)
	}
	return garder, apres, err
}
