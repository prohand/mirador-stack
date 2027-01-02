// SPDX-License-Identifier: GPL-3.0-or-later

package envoi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/version"
)

// Options d'un expéditeur.
type Options struct {
	URL   string
	Token string
	// En-têtes propres au format (ex. Content-Type, Content-Encoding).
	Entetes map[string]string
	// Délai maximal d'une requête.
	Delai time.Duration
	// Délai d'attente entre deux essais : de Min à Max, doublé à chaque échec.
	AttenteMin, AttenteMax time.Duration
	Journal                *slog.Logger
	// Client HTTP (remplaçable dans les tests).
	Client *http.Client
	// PauseRattrapage : pause entre deux lots quand d'autres attendent
	// (reprise après une coupure). Relecture du 21/11 : sans pause, la
	// reprise prenait tout le quota de la machine sur le serveur
	// (5 requêtes/s pour métriques, logs, configuration, direct…) et
	// faisait refuser les autres envois. 0 : 500 ms.
	PauseRattrapage time.Duration
	// Refus : suivi du token refusé (401/403), partagé avec les autres
	// envois et le battement (revue du 29/11, A6). nil : pas de suivi.
	Refus *Refus
	// Coupures : périodes sans envoi réussi et leur cause (SPEC § 195).
	// nil : pas de suivi.
	Coupures *Coupures
	// Reponse : en-têtes d'une réponse « reçu » (2xx). nil : pas lus.
	Reponse func(http.Header)
}

// pauseRattrapageDefaut : au plus 2 lots par seconde pendant une reprise.
const pauseRattrapageDefaut = 500 * time.Millisecond

// erreurPlusTard : refus 429/503 avec « Retry-After » (attente demandée).
type erreurPlusTard struct {
	err   error
	apres time.Duration
}

func (e *erreurPlusTard) Error() string { return e.err.Error() }
func (e *erreurPlusTard) Unwrap() error { return e.err }

// Expediteur vide une File vers une adresse HTTP, dans l'ordre, un lot à la fois.
type Expediteur struct {
	opt  Options
	file *File

	// Compteurs pour les métriques internes de l'agent.
	Envoyes     atomic.Uint64
	Echecs      atomic.Uint64
	Rejetes     atomic.Uint64 // lots refusés définitivement par le serveur (400)
	OctetsEnvoy atomic.Uint64

	// Fin de Tourner (revue du 29/11, A2) : à l'arrêt, l'agent l'attend
	// avant d'écrire la file sur disque (sinon le lot en cours d'envoi
	// pouvait partir ET être sauvé, donc renvoyé au démarrage suivant).
	lance   atomic.Bool
	enEchec atomic.Bool // le dernier envoi a échoué
	fini    chan struct{}
	finUnie sync.Once
}

// NewExpediteur prépare un expéditeur. Le client HTTP par défaut impose TLS 1.2
// minimum et vérifie le certificat avec les autorités du système.
func NewExpediteur(file *File, opt Options) *Expediteur {
	if opt.Delai == 0 {
		opt.Delai = 30 * time.Second
	}
	if opt.AttenteMin == 0 {
		opt.AttenteMin = time.Second
	}
	if opt.AttenteMax == 0 {
		opt.AttenteMax = 5 * time.Minute
	}
	if opt.Journal == nil {
		opt.Journal = slog.Default()
	}
	if opt.Client == nil {
		opt.Client = &http.Client{Timeout: opt.Delai, Transport: TransportServeur(), CheckRedirect: SansRedirection}
	}
	return &Expediteur{opt: opt, file: file, fini: make(chan struct{})}
}

// SansRedirection : les clients HTTP vers mirador-server ne suivent jamais
// une redirection (la réponse 3xx est rendue telle quelle, vue comme une
// erreur). Revue du 16/12, SPEC § 230 : sinon le token (en-tête
// Authorization, gardé par Go si l'hôte ne change pas, même en http://) ou
// le jeton d'enrôlement (corps renvoyé par une 307/308) pouvaient partir
// vers une autre adresse.
func SansRedirection(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// Attendre : attend (au plus delai) la fin de Tourner après l'arrêt de son
// contexte. Vrai si elle est finie (ou n'a jamais été lancée).
func (e *Expediteur) Attendre(delai time.Duration) bool {
	if !e.lance.Load() {
		return true
	}
	t := time.NewTimer(delai)
	defer t.Stop()
	select {
	case <-e.fini:
		return true
	case <-t.C:
		return false
	}
}

// erreurDefinitive : le serveur refuse ce lot pour toujours (inutile de réessayer).
var erreurDefinitive = errors.New("lot refusé par le serveur")

// recentToutesLes : pendant un rattrapage, écart entre deux envois du lot
// le plus récent. Moins que le plus petit délai d'« agent muet » (1 min).
const recentToutesLes = 20 * time.Second

// Tourner envoie les lots jusqu'à l'arrêt du contexte.
//
// Ordre : du plus ancien au plus récent, sauf au début d'une reprise
// (après un échec) : le lot le plus récent part d'abord, puis l'arriéré
// (revue du 29/11, A1 : la machine est vue tout de suite, l'alerte
// « agent muet » se ferme sans attendre la fin du rattrapage). Un long
// rattrapage dure plusieurs minutes : le plus récent repasse devant toutes
// les 20 s, sinon la machine redevenait « muette » en cours de route
// (revue du 22/12, SPEC § 285).
func (e *Expediteur) Tourner(ctx context.Context) {
	e.lance.Store(true)
	defer e.finUnie.Do(func() { close(e.fini) })
	attente := e.opt.AttenteMin
	// reprise : un envoi a échoué et la file n'a pas encore été vidée
	// depuis ; seulement là, les lots sont espacés (rattrapage).
	reprise := false
	// recentDabord : un envoi a échoué ; le prochain essai prend le lot
	// le plus récent.
	recentDabord := false
	var dernierRecent time.Time // dernier passage du lot le plus récent
	var renouv Renouveleur
	for {
		if ctx.Err() != nil {
			return
		}
		var lot []byte
		if recentDabord || reprise && time.Since(dernierRecent) >= recentToutesLes {
			lot, dernierRecent = e.file.Dernier(), time.Now()
		} else {
			lot = e.file.Premier()
		}
		if lot == nil {
			select {
			case <-ctx.Done():
				return
			case <-e.file.Signal():
				continue
			}
		}
		libre, err := e.envoyerSuivi(ctx, lot)
		if ctx.Err() == nil {
			// Un lot refusé pour toujours (400, 413) : le serveur a répondu,
			// la liaison marche.
			if errors.Is(err, erreurDefinitive) {
				e.opt.Coupures.Noter(nil)
			} else {
				e.opt.Coupures.Noter(err)
			}
		}
		if renouv.Noter(e.opt.Client, err) {
			e.opt.Journal.Info("serveur sans réponse : connexion renouvelée", "url", e.opt.URL)
		}
		// Token refusé depuis longtemps : plus d'écriture sur disque (A6).
		e.file.suspendreDisque(e.opt.Refus.Actif())
		switch {
		case err == nil:
			e.enEchec.Store(false)
			e.Envoyes.Add(1)
			e.OctetsEnvoy.Add(uint64(len(lot)))
			e.file.retirer(lot, libre)
			attente = e.opt.AttenteMin
			recentDabord = false
			lots, _, _ := e.file.Etat()
			attend := lots > 0 || e.file.OctetsDisque() > 0
			reprise = reprise && attend
			if reprise { // rattrapage après une coupure : on laisse de la place
				pause := e.opt.PauseRattrapage
				if pause <= 0 {
					pause = pauseRattrapageDefaut
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(pause):
				}
			}
			continue
		case errors.Is(err, erreurDefinitive):
			// Format refusé : le garder bloquerait toute la file.
			e.enEchec.Store(false)
			e.Rejetes.Add(1)
			e.file.retirer(lot, libre)
			e.opt.Journal.Error("lot rejeté par le serveur, abandonné", "url", e.opt.URL, "erreur", err)
			continue
		case ctx.Err() != nil:
			return // arrêt demandé pendant l'envoi : pas un échec
		}
		e.enEchec.Store(true)
		e.Echecs.Add(1)
		reprise, recentDabord = true, true
		// Attente avec aléa (± 20 %) pour que 25 agents ne reviennent pas tous
		// en même temps après une coupure du serveur.
		alea := time.Duration(float64(attente) * (0.8 + 0.4*rand.Float64())) // #nosec G404 -- aléa de délai, pas de sécurité
		var plusTard *erreurPlusTard
		if errors.As(err, &plusTard) {
			alea = max(alea, plusTard.apres) // attente demandée par le serveur
		}
		if e.opt.Refus.Actif() {
			// Token révoqué : un essai toutes les 5 min ; l'erreur claire est
			// écrite une fois par heure par Refus (pas un message par essai).
			alea = max(alea, RythmeTokenRefuse)
			e.opt.Journal.Debug("envoi refusé (token), nouvel essai plus tard", "url", e.opt.URL, "attente", alea.String())
		} else {
			e.opt.Journal.Warn("envoi en échec, nouvel essai plus tard",
				"url", e.opt.URL, "attente", attente.String(), "erreur", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(alea):
		}
		attente = min(attente*2, e.opt.AttenteMax)
	}
}

// EnEchec : le dernier envoi a échoué (serveur injoignable) et aucun n'a
// réussi depuis. À l'arrêt, inutile d'attendre que la file se vide.
func (e *Expediteur) EnEchec() bool { return e.enEchec.Load() }

// corpsSuivi : corps d'une requête qui dit quand le transport HTTP l'a
// fermé (il a fini de le lire). Revue du 16/12, SPEC § 230.3 : le transport
// peut le lire encore après la réponse (http.Client.Do : « the Body may be
// closed asynchronously after Do returns ») ; le tampon du lot n'est
// réutilisé qu'après.
type corpsSuivi struct {
	*bytes.Reader
	ouverts *atomic.Int32
	une     sync.Once
}

func (c *corpsSuivi) Close() error {
	c.une.Do(func() { c.ouverts.Add(-1) })
	return nil
}

// envoyer fait une requête POST avec le lot.
func (e *Expediteur) envoyer(ctx context.Context, lot []byte) error {
	_, err := e.envoyerSuivi(ctx, lot)
	return err
}

// envoyerSuivi : comme envoyer ; libre : le transport a fermé tous les
// corps de la requête (le premier, et ceux d'un nouvel essai par GetBody),
// le tampon du lot peut être réutilisé.
func (e *Expediteur) envoyerSuivi(ctx context.Context, lot []byte) (libre bool, err error) {
	var ouverts atomic.Int32
	defer func() { libre = ouverts.Load() == 0 }()
	corps := func() (io.ReadCloser, error) {
		ouverts.Add(1)
		return &corpsSuivi{Reader: bytes.NewReader(lot), ouverts: &ouverts}, nil
	}
	ctx, annuler := context.WithTimeout(ctx, e.opt.Delai)
	defer annuler()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.opt.URL, nil)
	if err != nil {
		return false, err
	}
	// Corps suivi : longueur et nouvel essai (GetBody) donnés à la main,
	// comme http.NewRequest le fait pour un bytes.Reader.
	if len(lot) > 0 {
		req.Body, _ = corps()
		req.GetBody = corps
		req.ContentLength = int64(len(lot))
	}
	req.Header.Set("Authorization", "Bearer "+e.opt.Token)
	req.Header.Set("User-Agent", "mirador-agent/"+version.Version)
	// Heure d'envoi : le serveur en déduit le décalage d'horloge (§ 16.4).
	req.Header.Set(protocole.EnteteHeure, strconv.FormatInt(time.Now().UnixMilli(), 10))
	for k, v := range e.opt.Entetes {
		req.Header.Set(k, v)
	}
	resp, err := e.opt.Client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	e.opt.Refus.Noter(resp.StatusCode)
	// Lit au plus 1 Kio de la réponse (message d'erreur) puis jette le reste,
	// pour pouvoir réutiliser la connexion.
	extrait, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))

	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		if e.opt.Reponse != nil {
			e.opt.Reponse(resp.Header)
		}
		return false, nil
	case resp.StatusCode == http.StatusBadRequest, resp.StatusCode == http.StatusRequestEntityTooLarge:
		// Lot invalide ou trop gros : le renvoyer ne changerait rien.
		return false, fmt.Errorf("%w : HTTP %d : %s", erreurDefinitive, resp.StatusCode, bytes.TrimSpace(extrait))
	default:
		// 401/403 (token refusé), 409 (horloge), 429 (limite ou quota), 5xx :
		// on réessaie plus tard, au plus tôt après « Retry-After ».
		var err error = &ErreurHTTP{Code: resp.StatusCode, Texte: string(bytes.TrimSpace(extrait))}
		if s, e := strconv.Atoi(resp.Header.Get("Retry-After")); e == nil && s > 0 {
			return false, &erreurPlusTard{err: err, apres: min(time.Duration(s)*time.Second, 10*time.Minute)}
		}
		return false, err
	}
}
