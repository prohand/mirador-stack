// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"mirador-stack/internal/atomique"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/direct"
	"mirador-stack/internal/agent/envoi"
	"mirador-stack/internal/agent/majagent"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/version"
)

// Lien : tout ce que l'agent demande à mirador-server en plus de l'envoi des
// données (SPEC.md § 16.7). C'est toujours l'agent qui demande ; le serveur ne
// peut que répondre, avec des valeurs typées.
//
//   - battement toutes les minutes (version, démarrage, état d'une mise à jour) ;
//   - configuration toutes les 5 min (ETag) : si elle change, elle est gardée
//     sur disque et l'agent redémarre proprement pour l'appliquer ;
//   - mise à jour (si MIRADOR_MAJ_AUTO=oui) toutes les 15 min : manifeste
//     vérifié AVANT le téléchargement, binaire vérifié, self-test, bascule,
//     redémarrage ; une version qui a déjà échoué n'est pas retentée, sauf
//     « Réessayer la mise à jour » demandé après l'échec (SPEC § 44) ;
//   - après une mise à jour : sans battement réussi en 10 min, retour à la
//     version précédente.
type Lien struct {
	Cfg          config.Agent // configuration en cours (locale + distante)
	Locale       config.Agent // configuration du seul fichier local
	Token        string
	Client       *http.Client
	Journal      *slog.Logger
	Empreinte    string                 // empreinte de la machine ('' : pas envoyée)
	Installateur *majagent.Installateur // nil : pas de mise à jour
	// Redemarrer arrête l'agent proprement ; systemd le relance.
	Redemarrer func(raison string)
	// Sonder (mirador-collector, SPEC § 108) : essais de sondes demandés
	// dans l'interface (« Vérifier maintenant »). nil : l'agent ne les
	// demande pas (le serveur n'en envoie alors aucun).
	Sonder func(noms []string)
	// Verifier (mirador-agent, SPEC § 127) : « Vérifier maintenant » demandé
	// dans l'interface : relevé complet tout de suite (l'assistant root est
	// relancé en plus). nil : l'agent ne le demande pas.
	Verifier func()
	// CSRSyslog : demande de certificat du syslog (mirador-collector), jointe
	// à chaque battement ('' : rien).
	CSRSyslog string
	// Refus : token refusé (401/403), suivi en commun avec les envois
	// (revue du 29/11, A6) : après 1 h, battement toutes les 5 min. nil :
	// pas de suivi.
	Refus *envoi.Refus
	// Coupures : coupures d'envoi des métriques à signaler au serveur
	// (SPEC § 195). nil : rien n'est signalé.
	Coupures *envoi.Coupures
	// Marche : arrêts imprévus et erreurs à signaler (SPEC § 559). nil : rien.
	Marche *Marche

	demarrage time.Time
	mu        sync.Mutex
	echecMaj  string // dernier échec de mise à jour (signalé au serveur)
	// majMaintenant : réveil de la boucle de mise à jour (actualisation demandée).
	majMaintenant chan struct{}
	confirme      chan struct{}
	unSucces      sync.Once
	// echange : échange de clés de la dernière réponse ; echangeDit : dernier
	// annoncé au serveur (SPEC § 575). Sous mu.
	echange, echangeDit string
	// cleDouble : clés de signature que la machine a (SPEC § 581), relues au
	// démarrage et après une adoption ; "" : à relire. Sous mu.
	cleDouble string

	// Rythmes (modifiables dans les tests).
	rythmeBattement, rythmeConfig, rythmeMaj, delaiEssai, premierDelai time.Duration
	// premierDelaiToken, rythmeToken : demandes de renouvellement du token
	// (SPEC § 196 ; 0 = rythmes normaux, raccourcis dans les tests).
	premierDelaiToken, rythmeToken time.Duration
	// delaiProxy : sans battement réussi dans ce délai, le proxy choisi dans
	// l'interface est abandonné pour le réglage local (SPEC § 174).
	delaiProxy time.Duration
	// attenteConfig : demande de configuration gardée ouverte par le serveur
	// (SPEC § 22 ; 0 = comme avant, une demande toutes les 5 min).
	attenteConfig time.Duration
	// derniereActualisation : relance de l'assistant root au plus une fois
	// par minute, même si l'interface en demande plus.
	derniereActualisation time.Time
	// enDirect : les relevés « en direct » partent (SPEC § 97).
	enDirect atomic.Bool
	// sansEvenements : le serveur ne connaît pas les pannes vues (SPEC § 98).
	sansEvenements atomic.Bool
	// sansCoupures : le serveur ne connaît pas les coupures (SPEC § 195).
	sansCoupures atomic.Bool
	// debitEvenements : pannes et connexions envoyées au serveur, débit
	// borné (SPEC § 181 (revue du 10/12), lien_direct.go).
	debitEvenements seauEvenements
	// debitEtats : simples changements des conteneurs (SPEC § 185), à part :
	// un « docker compose up » ne prive pas les vraies pannes de leur débit.
	debitEtats seauEvenements
	// releveDirect : relevé en direct (remplacé dans les tests ; nil = /proc).
	releveDirect func(time.Time) protocole.Direct
	// releveReseau : relevé « réseau seulement » (remplacé dans les tests ;
	// nil = /proc/net/dev).
	releveReseau func(time.Time) protocole.Direct
	// directReseau : le serveur ne demande que le réseau (page Bande
	// passante) ; mis à jour par chaque réponse du serveur.
	directReseau atomic.Bool
	// directWeb : une page Trafic web regarde (SPEC § 219, lot 2) : le
	// relevé porte aussi le trafic web de la seconde.
	directWeb atomic.Bool
	// Web : trafic web de la seconde (nil : rien à relever) ; actif faux :
	// fin de la capture.
	Web func(actif bool) *protocole.DirectWeb
	// FiltreWeb : filtre de la page Requêtes (SPEC § 219.16 ; nil : pas de
	// page Requêtes) ; nil si l'agent ne lit pas le trafic web.
	FiltreWeb func(*protocole.FiltreDirect)
	// directFiltre : filtre demandé par le serveur (nil : pas de page
	// Requêtes) ; mis à jour par chaque réponse du serveur.
	directFiltre atomic.Pointer[protocole.FiltreDirect]
	// webOrigine : le serveur comprend « qui a répondu » (SPEC § 599) ; mis
	// à jour par ses réponses. Faux : ces champs ne partent pas.
	webOrigine atomic.Bool
	// Conteneurs : processeur et mémoire des conteneurs pendant la seconde
	// écoulée (SPEC § 526) ; actif faux : fin. nil : pas de Docker.
	Conteneurs func(actif bool) []protocole.ConteneurDirect
	// directConteneurs : la page Conteneurs regarde ; mis à jour par chaque
	// réponse du serveur.
	directConteneurs atomic.Bool
	// HeuresWeb, HeuresWebRecues : classements horaires du trafic web à
	// envoyer après un battement (SPEC § 219, lot 3) ; nil : rien.
	// HeuresWebRecues reçoit les envois arrivés (ou refusés) eux-mêmes,
	// retirés par identité (revue du 16/12, SPEC § 230.3).
	HeuresWeb       func() []protocole.TraficWebHeure
	HeuresWebRecues func([]protocole.TraficWebHeure)
	// sansHeuresWeb : le serveur ne connaît pas les classements horaires.
	sansHeuresWeb atomic.Bool
	// ErreursWeb, GarderErreursWeb : 5xx gardées 24 h par le serveur (SPEC
	// § 219.17) : à envoyer ; réponse du serveur (garder ou non).
	ErreursWeb       func() protocole.TraficWebErreurs
	GarderErreursWeb func(oui bool)
	// sansErreursWeb : le serveur ne connaît pas les 5xx gardées ;
	// erreursWeb : le serveur les garde ; questionErreurs : prochaine
	// question au serveur (Unix, secondes).
	sansErreursWeb, erreursWeb atomic.Bool
	questionErreurs            atomic.Int64
	// AttaquesWeb, GarderAttaquesWeb : requêtes d'attaque (SPEC § 355),
	// même échange que les 5xx.
	AttaquesWeb                  func() protocole.AttaquesWeb
	GarderAttaquesWeb            func(oui bool)
	sansAttaquesWeb, attaquesWeb atomic.Bool
	questionAttaques             atomic.Int64
	// Direct : releveur du direct (mirador-collector : processus lus chez son
	// compagnon) ; nil : direct.Nouveau().
	Direct *direct.Releveur
}

// AttenteConfig : durée demandée au serveur pour garder la demande de
// configuration ouverte (sous les 45 s qu'il accorde au plus).
const AttenteConfig = 40 * time.Second

// repriseConfig : premier nouvel essai de la demande de configuration
// après une erreur, quand le serveur gardait la demande ouverte (puis 10 s,
// 20 s… jusqu'au rythme habituel). SPEC § 183. Variable : raccourcie dans
// les tests.
var repriseConfig = 5 * time.Second

// ReglerRythmes : pour les tests seulement (tout à 0 = rythmes normaux).
func (l *Lien) ReglerRythmes(battement, config, maj, essai, premier time.Duration) {
	l.rythmeBattement, l.rythmeConfig, l.rythmeMaj, l.delaiEssai, l.premierDelai = battement, config, maj, essai, premier
}

func (l *Lien) url(chemin string) string { return l.Cfg.Serveur + chemin }

func alea(d time.Duration) time.Duration {
	return time.Duration(float64(d) * (0.8 + 0.4*rand.Float64())) // #nosec G404 -- étalement des requêtes, pas de sécurité
}

// Tourner lance les boucles jusqu'à l'arrêt du contexte.
func (l *Lien) Tourner(ctx context.Context) {
	l.demarrage = time.Now()
	l.confirme = make(chan struct{})
	if l.rythmeBattement == 0 {
		// Premières demandes étalées : 25 agents ne demandent pas tous en même temps.
		l.rythmeBattement, l.rythmeConfig, l.rythmeMaj, l.delaiEssai, l.premierDelai =
			time.Minute, 5*time.Minute, 15*time.Minute, 10*time.Minute, time.Minute
		l.attenteConfig = AttenteConfig
	}
	if l.delaiProxy == 0 {
		l.delaiProxy = DelaiProxy
	}
	var wg sync.WaitGroup
	lancer := func(f func(context.Context)) {
		wg.Add(1)
		go func() { defer wg.Done(); f(ctx) }()
	}
	if l.Cfg.Proxy != l.Locale.Proxy {
		lancer(l.surveillerProxy)
	}
	lancer(l.boucleBattement)
	lancer(l.boucleConfig)
	lancer(l.boucleToken) // renouvellement du token (SPEC § 196)
	if l.Installateur != nil {
		lancer(l.surveillerEssai)
		if l.Cfg.MajAuto {
			lancer(l.boucleMaj)
		}
	}
	wg.Wait()
}

// DelaiProxy : temps laissé au proxy choisi dans l'interface pour joindre
// le serveur (SPEC § 174), sous les 10 min de l'essai d'une mise à jour.
const DelaiProxy = 5 * time.Minute

// ReglerProxy applique le proxy d'une configuration (MIRADOR_PROXY ou
// réglage de l'interface) aux échanges avec le serveur. Valeur déjà
// vérifiée (config.Valider) : une erreur laisse le réglage tel quel.
func ReglerProxy(valeur string) {
	if u, direct, err := config.LireProxy(valeur); err == nil {
		envoi.ReglerProxy(u, direct)
	}
}

// surveillerProxy : le proxy vient de l'interface (configuration distante).
// S'il ne mène pas au serveur (aucun battement réussi en DelaiProxy), retour
// au réglage du fichier local : une erreur de saisie dans l'interface ne
// coupe jamais une machine. Le réglage distant reste ignoré jusqu'au
// prochain démarrage de l'agent (nouvelle configuration comprise).
func (l *Lien) surveillerProxy(ctx context.Context) {
	select {
	case <-ctx.Done():
	case <-l.confirme:
	case <-time.After(l.delaiProxy):
		ReglerProxy(l.Locale.Proxy)
		if l.Client != nil {
			l.Client.CloseIdleConnections()
		}
		l.Journal.Warn("serveur injoignable par le proxy réglé dans l'interface : retour au réglage local",
			"proxy", ProxyLisible(l.Cfg.Proxy), "local", ProxyLisible(l.Locale.Proxy))
	}
}

// ProxyLisible : réglage de proxy pour le journal, mot de passe masqué.
func ProxyLisible(valeur string) string {
	u, direct, err := config.LireProxy(valeur)
	switch {
	case err != nil:
		return "invalide"
	case direct:
		return "direct"
	case u == nil:
		return "environnement"
	}
	return u.Redacted()
}

// etale : délai aléatoire entre 0 et premierDelai.
func (l *Lien) etale() time.Duration {
	return time.Duration(rand.Int64N(int64(l.premierDelai) + 1)) // #nosec G404 -- étalement, pas de sécurité
}

func attendre(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// requete : appel authentifié, réponse lue au plus max octets.
func (l *Lien) requete(ctx context.Context, methode, chemin string, corps []byte, entetes map[string]string, max int64) (*http.Response, []byte, error) {
	ctx, annuler := context.WithTimeout(ctx, 5*time.Minute)
	defer annuler()
	var r io.Reader
	if corps != nil {
		r = bytes.NewReader(corps)
	}
	req, err := http.NewRequestWithContext(ctx, methode, l.url(chemin), r)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+l.Token)
	req.Header.Set(protocole.EnteteProtocole, "1")
	req.Header.Set(protocole.EnteteVersion, version.Version)
	req.Header.Set(protocole.EnteteHeure, fmt.Sprint(time.Now().UnixMilli()))
	req.Header.Set(protocole.EnteteCapacites, Capacites)
	if l.Empreinte != "" {
		req.Header.Set(protocole.EnteteEmpreinte, l.Empreinte)
	}
	req.Header.Set("User-Agent", "mirador-agent/"+version.Version)
	for k, v := range entetes {
		req.Header.Set(k, v)
	}
	resp, err := l.Client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	l.mu.Lock()
	l.echange = protocole.NomEchange(resp.TLS)
	l.mu.Unlock()
	brut, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return resp, nil, err
	}
	if int64(len(brut)) > max {
		return resp, nil, errors.New("réponse trop grosse")
	}
	return resp, brut, nil
}

// --- Battement ---------------------------------------------------------------------

func (l *Lien) boucleBattement(ctx context.Context) {
	for {
		if err := l.battre(ctx); err != nil {
			l.Journal.Debug("battement en échec", "erreur", err)
		} else if l.echangeADire() {
			continue // premier battement : la liaison n'était pas encore connue
		}
		if !attendre(ctx, l.prochainBattement()) {
			return
		}
	}
}

// echangeADire : échange de clés connu, et aucun encore annoncé. Faux dès le
// battement suivant : un seul battement de plus par démarrage.
func (l *Lien) echangeADire() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.echange != "" && l.echangeDit == ""
}

// prochainBattement : attente avant le battement suivant ; 5 min au moins
// quand le token est refusé depuis plus d'une heure (revue du 29/11, A6).
func (l *Lien) prochainBattement() time.Duration {
	d := alea(l.rythmeBattement)
	if l.Refus.Actif() {
		d = max(d, alea(envoi.RythmeTokenRefuse))
	}
	return d
}

// cleDoubleADire : clés doubles de la machine, pour la page Mises à jour du
// serveur (SPEC § 581). Lues une fois : le script d'installation redémarre
// l'agent, et une adoption efface la valeur.
func (l *Lien) cleDoubleADire() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cleDouble != "" {
		return l.cleDouble
	}
	l.cleDouble = protocole.CleDoubleAucune
	if l.Installateur == nil || !l.Cfg.MajAuto {
		l.cleDouble = protocole.CleDoubleManuelle
	}
	if l.Installateur != nil {
		// Fichier illisible : la mise à jour échouera et le dira.
		if cles, err := majagent.ClesInstallees(l.Locale.FichierCles, l.Locale.FichierClesDoubles); err == nil {
			if e := majagent.EmpreintesDoubles(l.Installateur.Dossier, cles); len(e) > 0 {
				l.cleDouble = strings.Join(e, ",")
			}
		}
	}
	return l.cleDouble
}

func (l *Lien) battre(ctx context.Context) error {
	b := protocole.Battement{Version: version.Version, Architecture: runtime.GOARCH, Demarrage: l.demarrage, CSRSyslog: l.CSRSyslog}
	if l.Installateur != nil {
		if e, _ := l.Installateur.EnEssai(); l.Installateur.Revenu(e) {
			// Échec pas encore noté (noterEchecEssai) : dit quand même.
			b.MajEchec = tronquer(strings.TrimPrefix(e.Nouveau, majagent.ProduitCourant+"-")+" : retour à la version précédente", 200)
		} else if e != nil {
			b.MajEssai = e.Nouveau
		}
		if v, raison := l.Installateur.DernierEchec(); v != "" {
			b.MajEchec = tronquer(v+" : "+raison, 200)
		}
	}
	l.mu.Lock()
	if l.echecMaj != "" {
		b.MajEchec = tronquer(l.echecMaj, 200)
	}
	echange := l.echange
	l.mu.Unlock()
	cleDouble := l.cleDoubleADire()
	corps, err := json.Marshal(b)
	if err != nil {
		return err
	}
	resp, _, err := l.requete(ctx, http.MethodPost, protocole.CheminBattement, corps,
		map[string]string{"Content-Type": "application/json", protocole.EnteteEchange: echange, protocole.EnteteCleDouble: cleDouble}, 4<<10)
	if err != nil {
		return err
	}
	l.Refus.Noter(resp.StatusCode)
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if echange != "" {
		l.mu.Lock()
		l.echangeDit = echange
		l.mu.Unlock()
	}
	l.unSucces.Do(func() { close(l.confirme) })
	// Liaison revenue : coupures d'envoi signalées (SPEC § 195).
	l.envoyerCoupures(ctx)
	l.envoyerMarche(ctx)
	l.envoyerHeuresWeb(ctx)
	l.envoyerErreursWeb(ctx)
	l.envoyerAttaquesWeb(ctx)
	return nil
}

// tronquer garde les n premiers octets en ne coupant pas un caractère, et ne
// garde que les caractères acceptés par le serveur.
func tronquer(s string, n int) string {
	var out []rune
	taille := 0
	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(" .,:;/()'+_-", r) {
			r = ' ' // même liste que le serveur : le battement ne sera pas refusé
		}
		if taille += len(string(r)); taille > n {
			break
		}
		out = append(out, r)
	}
	return string(out)
}

// resteEssai : temps restant de l'essai, compté depuis son début (relecture
// du 21/11 : le délai repartait de zéro à chaque redémarrage, et une
// version qui plantait toutes les quelques minutes n'était jamais retirée).
// Horloge reculée : au plus le délai complet.
func resteEssai(debut time.Time, delai time.Duration, maintenant time.Time) time.Duration {
	if debut.IsZero() {
		return delai
	}
	reste := delai - maintenant.Sub(debut)
	return max(0, min(reste, delai))
}

// periodeEchecNonNote : temps entre deux essais de noter l'échec d'une mise à
// jour (disque plein). Variable : raccourcie dans les tests.
var periodeEchecNonNote = time.Minute

// surveillerEssai : après une mise à jour, le nouvel agent doit joindre le
// serveur dans le délai ; sinon, retour à la version précédente.
func (l *Lien) surveillerEssai(ctx context.Context) {
	e, err := l.Installateur.EnEssai()
	if err != nil || e == nil {
		return
	}
	if l.Installateur.Revenu(e) {
		l.noterEchecEssai(ctx, e)
		return
	}
	debut := e.Debut
	if e.Reprise.After(debut) {
		debut = e.Reprise
	}
	reste := resteEssai(debut, l.delaiEssai, time.Now())
	// Délai déjà passé au démarrage : la machine a été éteinte. La nouvelle
	// version n'a pas encore pu parler au serveur, elle a droit à un délai
	// complet, une seule fois.
	if reste == 0 && l.Installateur.Reprendre(e) {
		reste = l.delaiEssai
	}
	l.Journal.Info("nouvelle version en essai", "version", e.Nouveau, "delai", reste.Round(time.Second).String())
	select {
	case <-ctx.Done():
	case <-l.confirme:
		l.confirmerEssai(e)
	case <-time.After(reste):
		if err := l.Installateur.RetourArriere("serveur injoignable après la mise à jour"); err != nil {
			l.Journal.Error("retour arrière", "erreur", err)
			if !errors.Is(err, majagent.ErrEchecNonNote) {
				// Retour impossible (version précédente absente…) : cette
				// version reste, et l'essai finit dès que le serveur répond.
				// Sinon l'essai durerait toujours et plus aucune mise à jour
				// ne passerait.
				select {
				case <-ctx.Done():
				case <-l.confirme:
					l.confirmerEssai(e)
				}
				return
			}
		}
		l.Journal.Warn("pas de contact avec le serveur : retour à la version précédente", "version", e.Precedent)
		l.Redemarrer("retour arrière")
	}
}

// confirmerEssai : le serveur a répondu, la nouvelle version est gardée.
func (l *Lien) confirmerEssai(e *majagent.Essai) {
	if err := l.Installateur.Confirmer(); err != nil {
		l.Journal.Error("confirmation de la mise à jour", "erreur", err)
		return
	}
	l.Journal.Info("mise à jour confirmée", "version", e.Nouveau)
}

// noterEchecEssai : cet agent est la version remise par un retour arrière
// dont l'échec n'a pas pu être écrit (disque plein). On réessaie de le noter,
// sans redémarrer : avant, l'agent redémarrait sans fin. Tant que ce n'est
// pas noté, l'essai reste ouvert : la version cassée n'est pas réinstallée.
func (l *Lien) noterEchecEssai(ctx context.Context, e *majagent.Essai) {
	for dit := false; ; dit = true {
		err := l.Installateur.RetourArriere("retour à la version précédente")
		if err == nil {
			l.Journal.Warn("échec de la mise à jour noté, cette version reste en service", "echec", e.Nouveau)
			return
		}
		if !dit {
			l.Journal.Error("échec de la mise à jour impossible à noter (disque plein ?), nouvel essai chaque minute", "erreur", err)
		}
		if !attendre(ctx, periodeEchecNonNote) {
			return
		}
	}
}

// --- Configuration distante --------------------------------------------------------

func (l *Lien) boucleConfig(ctx context.Context) {
	r := &Recuperateur{URL: l.url(protocole.CheminConfig), Token: l.Token, Client: l.Client, Empreinte: l.Empreinte,
		Attendre: l.attenteConfig, DirectActif: l.enDirect.Load, AvecSonde: l.Sonder != nil, AvecVerif: l.Verifier != nil}
	if !attendre(ctx, l.etale()) {
		return
	}
	premiere := true
	// gardee : la dernière réponse venait d'un serveur qui garde la demande
	// ouverte ; reprise : attente avant le prochain essai après une erreur
	// (0 : pas d'erreur en cours).
	gardee, reprise := false, time.Duration(0)
	for {
		nonEnregistree := false
		rythme := l.rythmeConfig
		debut := time.Now()
		d, err := r.Recuperer(ctx)
		switch {
		case errors.Is(err, ErrInchange):
		case err != nil && ctx.Err() != nil:
			// Arrêt demandé : la demande en cours est coupée, rien à dire.
		case err != nil && l.Refus.Actif():
			// Token refusé : déjà dit une fois par heure (envoi.Refus), pas
			// un avertissement toutes les 5 min en plus.
			l.Journal.Debug("configuration distante non récupérée (token refusé)", "erreur", err)
		case err != nil:
			l.Journal.Warn("configuration distante non récupérée", "erreur", err)
		default:
			// Rythme pris seulement dans les bornes de la configuration
			// (5 min à 1 h) : une valeur hors bornes (refusée par appliquer)
			// faisait redemander sans attente (relecture du 21/11 : ~14 000
			// demandes par seconde).
			if d.Recuperation != nil {
				if r := time.Duration(*d.Recuperation); r >= 5*time.Minute && r <= time.Hour {
					rythme = r
				}
			}
			if !l.appliquer(d) {
				// Écriture impossible (disque plein…) : ETag oublié, sinon
				// le serveur répond « inchangé » et le changement est perdu
				// jusqu'au redémarrage de l'agent.
				r.etag = ""
				nonEnregistree = true
			}
		}
		// « Actualiser » demandé dans l'interface (pas à la toute première
		// réponse : une ancienne demande ne relance pas l'assistant à chaque
		// démarrage de l'agent).
		if err == nil || errors.Is(err, ErrInchange) {
			// Essais de sondes demandés (le collecteur ne fait que les
			// sondes de sa configuration ; un nom inconnu est ignoré).
			if l.Sonder != nil && r.Sonder > r.Sonde {
				if len(r.SonderNoms) > 0 {
					l.Sonder(r.SonderNoms)
				}
				r.Sonde = r.Sonder
			}
			// « Vérifier maintenant » (pas à la toute première réponse : une
			// ancienne demande n'est pas refaite au démarrage de l'agent).
			if l.Verifier != nil && r.Verifier > r.Verifie {
				if !premiere {
					l.Journal.Info("vérification demandée dans l'interface : relevé complet et assistant root")
					l.Verifier()
					l.actualiserRacine()
				}
				r.Verifie = r.Verifier
			}
			if r.Actualiser > r.Actualise {
				if !premiere {
					l.actualiserRacine()
					l.demanderMaj() // « Mettre à jour maintenant » passe aussi par là
				}
				r.Actualise = r.Actualiser
			}
			premiere = false
			// Une page regarde la machine (SPEC § 97) : relevés en direct.
			if r.Direct > 0 && !l.enDirect.Load() {
				l.directReseau.Store(r.DirectReseau)
				l.directWeb.Store(r.DirectWeb)
				l.directConteneurs.Store(r.DirectConteneurs)
				l.directFiltre.Store(r.DirectFiltre)
				l.webOrigine.Store(r.WebOrigine)
				l.enDirect.Store(true)
				go l.boucleDirect(ctx)
			}
		}
		// Serveur qui sait garder la demande ouverte : on en relance une
		// aussitôt (au plus une toutes les 2 s). Sinon : le rythme habituel
		// (5 min).
		attente := alea(rythme)
		switch {
		case nonEnregistree:
			// Disque plein : essais de plus en plus espacés, jusqu'à une
			// minute. Avant, le document entier était redemandé toutes les
			// 2 s, avec une erreur au journal à chaque fois.
			reprise = min(max(2*reprise, repriseConfig), time.Minute, rythme)
			attente = alea(reprise)
		case err == nil || errors.Is(err, ErrInchange):
			if r.Attente && r.Attendre > 0 {
				attente = max(0, 2*time.Second-time.Since(debut))
			}
			gardee, reprise = r.Attente && r.Attendre > 0, 0
		case gardee && ctx.Err() == nil && !l.Refus.Actif():
			// Erreur alors que le serveur gardait la demande ouverte : le
			// plus souvent un redémarrage du serveur (mise à jour), qui
			// coupe toutes les demandes en attente. Avant, l'agent attendait
			// alors 5 min : pas de direct, ni d'« Actualiser », ni de
			// « Vérifier » pendant ce temps (retour du 10/12, SPEC § 183).
			// Nouvel essai rapide, puis de plus en plus espacé : 5 s, 10 s,
			// 20 s… jusqu'au rythme habituel. Étalé (alea) : tout le parc ne
			// revient pas à la même seconde.
			reprise = min(max(2*reprise, repriseConfig), rythme)
			attente = alea(reprise)
		}
		if !attendre(ctx, attente) {
			return
		}
	}
}

// actualiserRacine : touche le fichier surveillé par l'unité systemd
// mirador-agent-root.path, qui relance aussitôt l'assistant root. Au plus une
// fois par minute. Sans cette unité (agent installé avant le 12/11), rien ne
// se passe : l'assistant repasse à son heure (15 min).
func (l *Lien) actualiserRacine() {
	l.mu.Lock()
	if time.Since(l.derniereActualisation) < time.Minute {
		l.mu.Unlock()
		return
	}
	l.derniereActualisation = time.Now()
	l.mu.Unlock()
	chemin := l.Locale.FichierActualiser
	if chemin == "" {
		return
	}
	if err := os.WriteFile(chemin, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o600); err != nil {
		l.Journal.Warn("demande de relance de l'assistant root impossible", "erreur", err)
		return
	}
	l.Journal.Info("actualisation demandée dans l'interface : assistant root relancé")
}

// appliquer : une configuration refusée est ignorée (la configuration en cours
// est gardée) ; une configuration différente est enregistrée puis l'agent
// redémarre pour l'appliquer à tous ses collecteurs. Renvoie false si le
// document n'a pas pu être enregistré (à redemander en entier).
func (l *Lien) appliquer(d *ConfigDistante) bool {
	// Comparaison sur la forme relue du disque : une liste vide reçue
	// (« [] ») est relue absente (omitempty) au démarrage suivant ; comparée
	// telle quelle, elle paraissait toujours nouvelle et le collecteur
	// redémarrait sans fin (revue du 27/11).
	if brut, err := json.Marshal(d); err == nil {
		if n, err := Decoder(bytes.NewReader(brut)); err == nil {
			d = n
		}
	}
	nouvelle, err := Appliquer(l.Locale, d)
	if err != nil {
		l.Journal.Error("configuration distante refusée, la configuration actuelle est gardée", "erreur", err)
		return true
	}
	if reflect.DeepEqual(nouvelle, l.Cfg) {
		return true
	}
	if err := EnregistrerConfig(l.Cfg.FichierConfigDistante, d); err != nil {
		l.Journal.Error("enregistrement de la configuration distante", "erreur", err)
		return false
	}
	l.Journal.Info("configuration distante modifiée : redémarrage pour l'appliquer")
	l.Redemarrer(RaisonConfiguration)
	return true
}

// RaisonConfiguration : redémarrage pour appliquer une configuration
// modifiée (relance sur place, sans passer par systemd).
const RaisonConfiguration = "configuration modifiée"

// EnregistrerConfig garde le document reçu (0600, écriture atomique avec
// fsync : paquet atomique, revue du 16/12).
func EnregistrerConfig(chemin string, d *ConfigDistante) error {
	brut, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return atomique.Ecrire(chemin, brut, 0o600)
}

// ConfigAuDemarrage : configuration locale complétée par la dernière
// configuration distante gardée sur disque (si elle est valable).
func ConfigAuDemarrage(locale config.Agent, journal *slog.Logger) config.Agent {
	if locale.Serveur == "" || locale.FichierConfigDistante == "" {
		return locale
	}
	f, err := os.Open(locale.FichierConfigDistante)
	if err != nil {
		return locale
	}
	defer f.Close()
	d, err := Decoder(f)
	if err == nil {
		var a config.Agent
		if a, err = Appliquer(locale, d); err == nil {
			return a
		}
	}
	journal.Warn("configuration distante gardée illisible ou refusée : configuration locale seule", "erreur", err)
	return locale
}

// --- Mise à jour -------------------------------------------------------------------

func (l *Lien) boucleMaj(ctx context.Context) {
	if !attendre(ctx, l.etale()+l.premierDelai) {
		return
	}
	var rateeDepuis time.Time // première vérification ratée d'affilée
	for {
		brute := l.mettreAJour(ctx)
		var passager bool
		var err error
		rateeDepuis, passager, err = filtrerVerification(brute, rateeDepuis, time.Now())
		l.mu.Lock()
		if err != nil {
			l.echecMaj = err.Error()
		} else {
			l.echecMaj = "" // plus d'erreur : le serveur ne garde pas un vieux message
		}
		l.mu.Unlock()
		switch {
		case passager:
			l.Journal.Warn("vérification de mise à jour impossible, nouvel essai plus tard", "erreur", brute)
		case err != nil:
			l.Journal.Error("mise à jour impossible", "erreur", err)
		}
		// Prochaine vérification : au rythme habituel, ou tout de suite si
		// l'interface demande « Actualiser » / « Mettre à jour maintenant ».
		select {
		case <-ctx.Done():
			return
		case <-time.After(alea(l.rythmeMaj)):
		case <-l.reveilMaj():
		}
	}
}

// dureeVerifRatee : une vérification de mise à jour impossible (réseau,
// serveur indisponible) n'est signalée au serveur qu'après ce temps.
const dureeVerifRatee = 6 * time.Hour

// filtrerVerification : une vérification impossible (réseau, serveur qui
// redémarre : HTTP 502 du proxy) n'est pas un échec de mise à jour, rien
// n'a été essayé. Elle n'est signalée au serveur que si elle dure
// dureeVerifRatee (SPEC § 61). Renvoie le début des vérifications
// ratées d'affilée, vrai si l'erreur est passée sous silence, et l'erreur
// à signaler au serveur (nil sinon).
func filtrerVerification(err error, depuis, maintenant time.Time) (time.Time, bool, error) {
	var verif *errVerification
	if !errors.As(err, &verif) {
		return time.Time{}, false, err
	}
	if depuis.IsZero() {
		depuis = maintenant
	}
	if maintenant.Sub(depuis) < dureeVerifRatee {
		return depuis, true, nil
	}
	return depuis, false, fmt.Errorf("vérification impossible depuis %s : %w", dureeVerifRatee, err)
}

// errVerification : la question « quelle version ? » n'a pas eu de
// réponse ; rien n'a été téléchargé ni installé.
type errVerification struct{ err error }

func (e *errVerification) Error() string { return e.err.Error() }
func (e *errVerification) Unwrap() error { return e.err }

// reveilMaj : canal signalé quand une actualisation arrive (SPEC § 44).
func (l *Lien) reveilMaj() chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.majMaintenant == nil {
		l.majMaintenant = make(chan struct{}, 1)
	}
	return l.majMaintenant
}

// demanderMaj : réveille la boucle de mise à jour (sans bloquer).
func (l *Lien) demanderMaj() {
	ch := l.reveilMaj()
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (l *Lien) mettreAJour(ctx context.Context) error {
	if e, _ := l.Installateur.EnEssai(); e != nil {
		return nil // un essai est déjà en cours
	}
	resp, brut, err := l.requete(ctx, http.MethodGet, protocole.CheminMaj, nil, map[string]string{protocole.EnteteSignatures: "1"}, 16<<10)
	if err != nil {
		return &errVerification{err}
	}
	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
		return &errVerification{fmt.Errorf("version assignée : HTTP %d", resp.StatusCode)}
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("version assignée : HTTP %d", resp.StatusCode)
	}
	var rep protocole.ReponseMaj
	dec := json.NewDecoder(bytes.NewReader(brut))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rep); err != nil {
		return fmt.Errorf("réponse illisible : %w", err)
	}
	m := rep.Manifeste
	if m == nil || m.Version == version.Version {
		return nil
	}
	m.Signatures = rep.Signatures
	if v, _ := l.Installateur.DernierEchec(); v == m.Version {
		// Déjà essayée sans succès : attendre une autre version, sauf si
		// l'interface demande de réessayer après cet échec (SPEC § 44).
		if rep.Reessai <= 0 || !l.Installateur.EffacerEchecAvant(time.Unix(rep.Reessai, 0)) {
			return nil
		}
		l.Journal.Info("nouvel essai de mise à jour demandé dans l'interface", "version", m.Version)
	}
	// Signature, cohérence et anti-retour arrière vérifiés AVANT de télécharger,
	// avec les clés posées à l'installation (fichier root, relu à chaque fois :
	// une rotation faite par l'administrateur est vue sans redémarrage).
	cles, err := majagent.ClesInstallees(l.Locale.FichierCles, l.Locale.FichierClesDoubles)
	if err != nil {
		return fmt.Errorf("version %s refusée : clés de signature : %w", m.Version, err)
	}
	// Nouvelle clé de signature (SPEC § 579) : déjà adoptée, ou reçue avec
	// cette version.
	cles, adoptee, err := majagent.AvecNouvelleCle(l.Installateur.Dossier, cles, m, rep.NouvelleCle)
	if err != nil {
		return fmt.Errorf("version %s refusée : %w", m.Version, err)
	}
	if err := majagent.VerifierManifeste(m, version.Version, cles); err != nil {
		return fmt.Errorf("version %s refusée : %w", m.Version, err)
	}
	if adoptee != nil {
		if err := majagent.GarderAnnonce(l.Installateur.Dossier, adoptee); err != nil {
			return fmt.Errorf("version %s : nouvelle clé de signature pas gardée : %w", m.Version, err)
		}
		l.mu.Lock()
		l.cleDouble = "" // à relire : l'installation qui suit peut échouer
		l.mu.Unlock()
		l.Journal.Info("nouvelle clé de signature adoptée : les deux signatures sont exigées", "empreinte", majagent.EmpreinteCle(adoptee.Cle))
	}
	q := url.Values{protocole.ParametreVersion: {m.Version}, protocole.ParametreArchitecture: {m.Architecture}}
	resp, binaire, err := l.requete(ctx, http.MethodGet, protocole.CheminBinaire+"?"+q.Encode(), nil, nil, majagent.TailleMax)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("binaire %s : HTTP %d", m.Version, resp.StatusCode)
	}
	if err := l.Installateur.Installer(ctx, m, binaire); err != nil {
		return fmt.Errorf("installation de %s : %w", m.Version, err)
	}
	l.Journal.Info("nouvelle version installée : redémarrage", "version", m.Version)
	l.Redemarrer("mise à jour " + m.Version)
	return nil
}
