// SPDX-License-Identifier: GPL-3.0-or-later

// Package agent assemble les collecteurs, l'encodeur et l'envoi.
//
// Étape 2 (SPEC.md § 13) : l'agent envoie directement vers VictoriaMetrics
// (remote write) derrière le nginx actuel, en parallèle d'Alloy.
package agent

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/metrics"
	"sync/atomic"
	"time"

	"mirador-stack/internal/agent/collect"
	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/direct"
	"mirador-stack/internal/agent/envoi"
	"mirador-stack/internal/agent/journal"
	mm "mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/agent/racine"
	"mirador-stack/internal/agent/remotewrite"
	"mirador-stack/internal/gardien"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/version"
)

// Agent tient l'état d'un agent en marche.
type Agent struct {
	cfg         config.Agent
	journal     *slog.Logger
	collecteurs []collect.Collecteur
	lot         *mm.Batch
	enc         remotewrite.Encoder
	file        *envoi.File
	exp         *envoi.Expediteur
	logs        *chaineLogs // nil si les logs sont désactivés

	// Statistiques par collecteur (métriques internes).
	duree   map[string]time.Duration
	erreurs map[string]uint64
	// repos : collecteurs tombés sur une erreur imprévue, laissés de côté un
	// moment (SPEC § 557).
	repos map[string]*repos

	cycle   uint64
	interne interne
	// reveil : panne vue (SPEC § 98) : un relevé tout de suite, sans attendre.
	reveil chan struct{}
	// allegeur : envoi allégé (SPEC § 100) ; nil = désactivé.
	allegeur *mm.Allegeur
	// complet : le prochain réveil fait un relevé complet (« Vérifier
	// maintenant », SPEC § 127), collecteurs lents compris.
	complet atomic.Bool
	// avecDocker : le prochain relevé urgent lit aussi Docker (conteneur
	// vu en direct, SPEC § 185) ; d'habitude Docker est un collecteur lent.
	avecDocker atomic.Bool
	// refus : token refusé par le serveur (revue du 29/11, A6), suivi en
	// commun par les envois de métriques, de logs et le battement.
	refus *envoi.Refus
	// coupures : périodes sans envoi réussi des métriques (SPEC § 195),
	// envoyées au serveur par le lien quand la liaison revient.
	coupures *envoi.Coupures
	// saut : saut de l'horloge du système entre deux relevés (A4).
	saut sautHorloge
	// web : rôles du collecteur du trafic web, trouvés une fois dans
	// NouveauAvec (revue du 16/12, SPEC § 230.4 : avant, cherchés parmi
	// tous les collecteurs à chaque appel, chaque seconde en direct).
	// nil : pas de trafic web sur cette machine.
	web struct {
		direct  directWeb
		filtre  filtreWeb
		heures  heuresWeb
		erreurs erreursWeb
	}
	// conteneurs : lecture en direct (SPEC § 526) ; nil : pas de Docker suivi.
	conteneurs *direct.Conteneurs
	// nonSauves : lots retirés de la mémoire par Sauver sans être écrits
	// sur disque (écriture refusée) : perdus, comptés par Bilan.
	nonSauves int
}

// Nouveau prépare l'agent (rien ne tourne encore).
func Nouveau(cfg config.Agent, token string, journal *slog.Logger) *Agent {
	return NouveauAvec(cfg, token, journal, Options{Collecteurs: Collecteurs(cfg, journal), Job: "node"})
}

// Options : ce qui distingue mirador-collector de l'agent (SPEC § 23.13) :
// ses propres collecteurs (équipements du LAN) et son étiquette « job ».
type Options struct {
	Collecteurs []collect.Collecteur
	Job         string
}

// NouveauAvec prépare un agent avec ces collecteurs (même boucle de collecte,
// même file et même envoi que l'agent).
func NouveauAvec(cfg config.Agent, token string, journal *slog.Logger, opt Options) *Agent {
	// Rythme plus lent que 1 min (ancien réglage, jusqu'à 5 min) : ramené à
	// 1 min (revue du 19/12, SPEC § 245 ; voir config.IntervalleMaxUtile).
	if cfg.Intervalle > config.IntervalleMaxUtile {
		journal.Warn("intervalle de collecte ramené à 1 min (au-delà, courbes et alertes faussées)",
			"reglage", cfg.Intervalle.String())
		cfg.Intervalle = config.IntervalleMaxUtile
	}
	common := []mm.Label{
		mm.L("instance", cfg.Nom),
		mm.L("job", opt.Job),
	}
	// Site et env facultatifs avec mirador-server : il les impose d'après la
	// fiche de la machine (choisis dans l'interface).
	if cfg.Site != "" {
		common = append(common, mm.L("site", cfg.Site))
	}
	if cfg.Env != "" {
		common = append(common, mm.L("env", cfg.Env))
	}
	a := &Agent{reveil: make(chan struct{}, 1),
		cfg:         cfg,
		journal:     journal,
		collecteurs: opt.Collecteurs,
		lot:         mm.NewBatch(1024, common),
		file:        envoi.NewFile(cfg.TamponMetriques),
		duree:       make(map[string]time.Duration),
		erreurs:     make(map[string]uint64),
	}
	a.interne.init(cfg.RacineProc)
	// Points de plus de 24 h écartés par le serveur : inutile de les
	// envoyer après une longue coupure (revue du 29/11, A1).
	a.file.LimiterAge(envoi.AgeMaxMetriques)
	a.refus = &envoi.Refus{Journal: journal}
	a.coupures = &envoi.Coupures{Journal: journal}
	if cfg.EnvoiAllege {
		a.allegeur = mm.NouvelAllegeur((2 * time.Minute).Milliseconds())
	}
	a.logs = nouvelleChaineLogs(cfg, token, journal, a.refus)
	// Collecteurs qui écoutent le journal du système (trafic web, SPEC § 219).
	for _, c := range opt.Collecteurs {
		if e, ok := c.(ecouteJournal); ok && a.logs != nil {
			a.logs.ecoute = e.Journal
		}
		// Rôles du trafic web : le premier collecteur qui les tient.
		if d, ok := c.(conteneursEnMarche); ok && a.conteneurs == nil {
			a.conteneurs = &direct.Conteneurs{Liste: d.EnMarche}
		}
		if d, ok := c.(directWeb); ok && a.web.direct == nil {
			a.web.direct = d
		}
		if d, ok := c.(filtreWeb); ok && a.web.filtre == nil {
			a.web.filtre = d
		}
		if h, ok := c.(heuresWeb); ok && a.web.heures == nil {
			a.web.heures = h
		}
		if e, ok := c.(erreursWeb); ok && a.web.erreurs == nil {
			a.web.erreurs = e
		}
	}
	a.exp = envoi.NewExpediteur(a.file, envoi.Options{
		URL:   cfg.URLMetriques,
		Token: token,
		Entetes: cfg.EntetesMachine(map[string]string{
			"Content-Type":                      "application/x-protobuf",
			"Content-Encoding":                  "snappy",
			"X-Prometheus-Remote-Write-Version": "0.1.0",
		}),
		Journal:  journal,
		Refus:    a.refus,
		Coupures: a.coupures,
	})
	return a
}

// RefusToken : suivi du token refusé, à partager avec le battement
// (distant.Lien.Refus) pour qu'il s'espace lui aussi (revue du 29/11, A6).
func (a *Agent) RefusToken() *envoi.Refus { return a.refus }

// Coupures : coupures d'envoi des métriques, à donner au lien
// (distant.Lien.Coupures) qui les envoie au serveur (SPEC § 195).
func (a *Agent) Coupures() *envoi.Coupures { return a.coupures }

// Envoyer vide la file vers le serveur jusqu'à l'arrêt de ctx. Il tourne à
// part de la collecte : à l'arrêt, on peut finir d'envoyer après la dernière
// collecte.
func (a *Agent) Envoyer(ctx context.Context) { a.exp.Tourner(ctx) }

// TournerLogs lit le journal et envoie les logs (rien si désactivés).
// La lecture s'arrête avec ctxLecture, l'envoi avec ctxEnvoi.
// SignalerConnexions : connexions SSH réussies lues dans le journal,
// envoyées au serveur (demande du 27/11). Sans chaîne de logs (journal
// désactivé), rien n'est lu.
func (a *Agent) SignalerConnexions(f func(protocole.EvenementAgent)) {
	if a.logs != nil && a.logs.traitement != nil {
		a.logs.traitement.SignalerConnexions(f)
	}
}

func (a *Agent) TournerLogs(ctxLecture, ctxEnvoi context.Context) {
	if a.logs != nil {
		a.logs.tourner(ctxLecture, ctxEnvoi)
	}
}

// espaceUrgent : écart minimal entre deux relevés urgents (SPEC § 185).
// Avant : un seul par intervalle (30 s) ; un conteneur arrêté puis relancé
// 5 s plus tard attendait donc le relevé suivant pour être vu de nouveau.
// Une rafale (service ou conteneur en boucle) reste bornée : au plus un
// relevé urgent toutes les 5 s, et la veille ne signale chaque objet
// qu'une fois par minute.
var espaceUrgent = 5 * time.Second

// ecouteJournal : collecteur qui lit aussi les entrées du journal du système.
type ecouteJournal interface{ Journal(*journal.Entree) }

// directWeb : collecteur qui sait faire le direct du trafic web (SPEC
// § 219, lot 2).
type directWeb interface {
	ReleverDirect(actif bool) *protocole.DirectWeb
}

// ReleveWeb : trafic web de la seconde écoulée pour le direct (nil : pas de
// lecture du trafic web sur cette machine, ou première seconde). actif
// faux : la capture s'arrête.
func (a *Agent) ReleveWeb(actif bool) *protocole.DirectWeb {
	if a.web.direct == nil {
		return nil
	}
	return a.web.direct.ReleverDirect(actif)
}

// conteneursEnMarche : collecteur Docker (SPEC § 526).
type conteneursEnMarche interface{ EnMarche() []direct.Conteneur }

// ReleveConteneurs : processeur et mémoire des conteneurs pendant la seconde
// écoulée. actif faux : la page est fermée.
func (a *Agent) ReleveConteneurs(actif bool) []protocole.ConteneurDirect {
	if !actif {
		a.conteneurs.Oublier()
		return nil
	}
	return a.conteneurs.Relever(time.Now())
}

// filtreWeb : collecteur qui sait filtrer les lignes du direct (page
// Requêtes, SPEC § 219.16).
type filtreWeb interface {
	FiltrerDirect(f *protocole.FiltreDirect)
}

// FiltreWeb : filtre de la page Requêtes pour les secondes suivantes (nil :
// pas de page Requêtes).
func (a *Agent) FiltreWeb(f *protocole.FiltreDirect) {
	if a.web.filtre != nil {
		a.web.filtre.FiltrerDirect(f)
	}
}

// heuresWeb : collecteur qui garde les classements horaires du trafic web
// (SPEC § 219, lot 3).
type heuresWeb interface {
	HeuresFinies() []protocole.TraficWebHeure
	HeuresRecues(h []protocole.TraficWebHeure)
}

// HeuresWeb : classements horaires du trafic web à envoyer au serveur.
func (a *Agent) HeuresWeb() []protocole.TraficWebHeure {
	if a.web.heures == nil {
		return nil
	}
	return a.web.heures.HeuresFinies()
}

// HeuresWebRecues : ces heures (rendues par HeuresWeb) sont arrivées (ou
// refusées) : oubliées (retrait par identité, revue du 16/12).
func (a *Agent) HeuresWebRecues(recues []protocole.TraficWebHeure) {
	if a.web.heures != nil {
		a.web.heures.HeuresRecues(recues)
	}
}

// erreursWeb : collecteur qui garde les 5xx pour le serveur (SPEC § 219.17).
type erreursWeb interface {
	GarderErreurs(oui bool)
	Erreurs5xx() protocole.TraficWebErreurs
	// Requêtes d'attaque (SPEC § 355).
	GarderAttaques(oui bool)
	Attaques() protocole.AttaquesWeb
}

// ErreursWeb : 5xx à envoyer au serveur (vide sans trafic web).
func (a *Agent) ErreursWeb() protocole.TraficWebErreurs {
	if a.web.erreurs == nil {
		return protocole.TraficWebErreurs{}
	}
	return a.web.erreurs.Erreurs5xx()
}

// AttaquesWeb : requêtes d'attaque à envoyer (vide sans trafic web).
func (a *Agent) AttaquesWeb() protocole.AttaquesWeb {
	if a.web.erreurs == nil {
		return protocole.AttaquesWeb{}
	}
	return a.web.erreurs.Attaques()
}

// GarderAttaquesWeb : réponse du serveur (les veut-il ?).
func (a *Agent) GarderAttaquesWeb(oui bool) {
	if a.web.erreurs != nil {
		a.web.erreurs.GarderAttaques(oui)
	}
}

// GarderErreursWeb : réponse du serveur (garder les 5xx ou non).
func (a *Agent) GarderErreursWeb(oui bool) {
	if a.web.erreurs != nil {
		a.web.erreurs.GarderErreurs(oui)
	}
}

// tacheFond : collecteur qui lit en continu entre deux relevés (journaux
// d'accès du trafic web, SPEC § 219 ; checks, revue du 16/12, SPEC § 230) ;
// arrêté avec la collecte.
type tacheFond interface{ Tourner(context.Context) }

// Tourner collecte jusqu'à l'arrêt du contexte.
func (a *Agent) Tourner(ctx context.Context) {
	for _, c := range a.collecteurs {
		if t, ok := c.(tacheFond); ok {
			go gardien.Lancer(ctx, "relevé : "+c.Nom(), t.Tourner)
		}
	}
	// Un collecteur « lent » tourne une fois tous les n cycles.
	n := uint64(a.cfg.IntervalleLent / a.cfg.Intervalle) // #nosec G115 -- durées validées positives (config.Valider)
	if n == 0 {
		n = 1
	}
	ticker := time.NewTicker(a.cfg.Intervalle)
	defer ticker.Stop()
	debut := time.Now()
	normal := func() {
		maintenant := time.Now()
		a.verifierHorloge(maintenant, debut)
		a.Cycle(maintenant, a.cycle%n == 0)
		a.cycle++
	}
	normal()
	var dernierUrgent time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			normal()
		case <-a.reveil:
			// Pas plus d'un relevé urgent toutes les 5 s.
			if reste := espaceUrgent - time.Since(dernierUrgent); reste > 0 {
				select {
				case <-ctx.Done():
					return
				case <-time.After(reste):
				}
			}
			// Panne vue (SPEC § 98) : relevé rapide tout de suite (les
			// collecteurs lents gardent leur rythme), en plus du rythme habituel.
			// « Vérifier maintenant » (SPEC § 127) : relevé complet.
			if a.complet.Swap(false) {
				a.Cycle(time.Now(), true)
			} else {
				a.cycleUrgent(time.Now())
			}
			dernierUrgent = time.Now()
		}
	}
}

// verifierHorloge : saut de l'heure du système depuis le relevé précédent
// (revue du 29/11, A4), écrit au journal (une ligne par 10 min au plus).
func (a *Agent) verifierHorloge(maintenant, debut time.Time) {
	// Round(0) retire la lecture monotone : seule l'heure murale compte ;
	// Sub(debut) utilise l'horloge monotone.
	ecart, signaler := a.saut.noter(maintenant.Round(0), maintenant.Sub(debut))
	if !signaler {
		return
	}
	sens := "avancé"
	if ecart < 0 {
		sens = "reculé"
	}
	a.journal.Warn("saut d'horloge : l'heure du système a "+sens+" de "+ecart.Abs().Round(time.Second).String()+
		" entre deux relevés (réglage manuel, NTP, retour de veille ?) ; points datés avec la nouvelle heure",
		"ecart", ecart.Round(time.Second).String(), "heure", maintenant.Format(time.DateTime))
}

// ActiverTamponDisque (SPEC § 100) : les lots qui ne tiennent plus en
// mémoire pendant une coupure vont sur disque (70 % pour les métriques,
// 30 % pour les logs). Appelé au démarrage par mirador-agent et, depuis la
// revue du 29/11 (A3), par mirador-collector (jamais par les tests).
func (a *Agent) ActiverTamponDisque() {
	cfg := a.cfg
	if cfg.TamponDisque <= 0 || cfg.DossierTampon == "" {
		return
	}
	if d, err := envoi.OuvrirDebord(filepath.Join(cfg.DossierTampon, "metriques"), int64(cfg.TamponDisque)*7/10, cfg.TamponMetriques); err == nil {
		d.Journal = a.journal // erreurs d'écriture (A7)
		a.file.AvecDisque(d)
	} else {
		a.journal.Warn("tampon disque des métriques indisponible", "erreur", err)
	}
	if a.logs != nil {
		if d, err := envoi.OuvrirDebord(filepath.Join(cfg.DossierTampon, "logs"), int64(cfg.TamponDisque)*3/10, cfg.TamponLogs); err == nil {
			d.Journal = a.journal
			a.logs.file.AvecDisque(d)
		} else {
			a.journal.Warn("tampon disque des logs indisponible", "erreur", err)
		}
	}
}

// Reveiller : un relevé tout de suite (panne vue, SPEC § 98). Sans effet
// si un relevé est déjà demandé.
func (a *Agent) Reveiller() {
	select {
	case a.reveil <- struct{}{}:
	default:
	}
}

// ReveillerDocker : relevé urgent qui lit aussi Docker (conteneur arrêté,
// démarré, tué ou malade, vu en direct : SPEC § 185).
func (a *Agent) ReveillerDocker() {
	a.avecDocker.Store(true)
	a.Reveiller()
}

// VerifierMaintenant : relevé complet tout de suite (« Vérifier maintenant »
// dans l'interface, SPEC § 127) : rien n'est lancé de plus que d'habitude.
func (a *Agent) VerifierMaintenant() {
	a.complet.Store(true)
	a.Reveiller()
}

// Cycle fait une collecte complète et met le lot dans la file d'envoi.
func (a *Agent) Cycle(maintenant time.Time, avecLents bool) {
	a.Remplir(maintenant, avecLents)
	a.mettreEnFile()
}

// cycleUrgent : relevé après une panne vue (SPEC § 98) : collecteurs
// rapides, plus systemd (lent d'habitude) pour que l'état « failed » parte
// tout de suite, plus Docker après un événement d'un conteneur (SPEC § 185).
func (a *Agent) cycleUrgent(maintenant time.Time) {
	docker := a.avecDocker.Swap(false)
	a.remplir(maintenant, func(c collect.Collecteur) bool {
		return !c.Lent() || c.Nom() == "systemd" || (docker && c.Nom() == "docker")
	})
	a.mettreEnFile()
}

// mettreEnFile : lot allégé, encodé puis mis dans la file d'envoi. Commun
// au relevé normal et au relevé urgent (revue du 16/12, SPEC § 230.4).
func (a *Agent) mettreEnFile() {
	if a.allegeur != nil {
		a.allegeur.Filtrer(a.lot)
	}
	donnees := a.enc.Encode(a.file.Prendre(), a.lot)
	if !a.file.Ajouter(donnees) {
		a.journal.Warn("lot trop gros pour le tampon, abandonné", "octets", len(donnees))
	}
}

// Remplir exécute les collecteurs et remplit le lot (sans l'envoyer).
func (a *Agent) Remplir(maintenant time.Time, avecLents bool) *mm.Batch {
	return a.remplir(maintenant, func(c collect.Collecteur) bool { return avecLents || !c.Lent() })
}

func (a *Agent) remplir(maintenant time.Time, garder func(collect.Collecteur) bool) *mm.Batch {
	a.lot.Reset(maintenant.UnixMilli())
	// Métriques désactivées (« logs seulement ») : seules les métriques de
	// l'agent partent (il reste visible et supervisé), plus uname : la
	// règle AgentMuet lit node_uname_info (revue du 19/12, SPEC § 245 ;
	// avant, fausse alerte « Agent muet » pendant 24 h, puis jamais
	// d'alerte rapide si l'agent s'arrêtait vraiment).
	for _, c := range a.collecteurs {
		if !a.cfg.Metriques && c.Nom() != "uname" {
			continue
		}
		if !garder(c) {
			continue
		}
		debut := time.Now()
		if r := a.repos[c.Nom()]; r != nil && debut.Before(r.fin) {
			continue
		}
		if err := a.collecter(c, debut); err != nil {
			a.erreurs[c.Nom()]++
			a.journal.Debug("collecteur en erreur", "collecteur", c.Nom(), "erreur", err)
		}
		a.duree[c.Nom()] = time.Since(debut)
	}
	a.ajouterInternes()
	return a.lot
}

// repos : attente avant de réessayer un collecteur, de plus en plus longue.
type repos struct {
	fin  time.Time
	fois int
}

var attentesRepos = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour}

// collecter : un collecteur. S'il tombe sur une erreur imprévue, les autres
// mesures partent quand même et lui se repose (SPEC § 557). Ce qu'il avait
// déjà ajouté au lot est gardé.
func (a *Agent) collecter(c collect.Collecteur, t time.Time) (err error) {
	defer func() {
		if p := recover(); p != nil {
			gardien.Signaler("relevé : "+c.Nom(), p)
			if a.repos == nil {
				a.repos = map[string]*repos{}
			}
			r := a.repos[c.Nom()]
			if r == nil {
				r = &repos{}
				a.repos[c.Nom()] = r
			}
			r.fin = t.Add(attentesRepos[min(r.fois, len(attentesRepos)-1)])
			r.fois++
			err = errors.New("erreur imprévue")
		}
	}()
	return c.Collecter(a.lot)
}

// --- Métriques internes de l'agent (supervision de la supervision) ------------

// interne lit la consommation de l'agent sans allocation.
type interne struct {
	statm  string
	lect   []byte
	echant []metrics.Sample
	page   float64
}

func (i *interne) init(proc string) {
	i.statm = filepath.Join(proc, "self", "statm")
	i.lect = make([]byte, 0, 256)
	i.echant = []metrics.Sample{
		{Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/sched/goroutines:goroutines"},
	}
	i.page = float64(os.Getpagesize())
}

// collecteLente : au-delà, la durée d'un collecteur est envoyée.
const collecteLente = 500 * time.Millisecond

func (a *Agent) ajouterInternes() {
	b := a.lot
	b.Add("mirador_agent_info", 1, mm.L("version", version.Version))
	// Rythme d'envoi (revue du 19/12, SPEC § 245) : la règle AgentMuet
	// attend deux relevés manqués avant d'alerter (1 min au moins).
	b.Add("mirador_agent_intervalle_secondes", a.cfg.Intervalle.Seconds())
	// Conteneur (LXC, Docker…) : matériel de l'hôte ignoré (SPEC § 125).
	if g := collect.Conteneur(); g != "" {
		b.Add("mirador_agent_conteneur", 1, mm.L("genre", g))
	}
	// Revue du 16/12, SPEC § 230.3 : mémoire illisible (FreeBSD sans
	// /proc) : pas de point, plutôt qu'une valeur 0 fausse.
	if rss, ok := a.interne.rss(); ok {
		b.Add("mirador_agent_resident_memory_bytes", rss)
	}
	// Envoi allégé et tampon disque (SPEC § 100).
	if a.allegeur != nil {
		b.Add("mirador_agent_points_economises_total", float64(a.allegeur.Economises))
	}
	b.Add("mirador_agent_tampon_disque_octets", float64(a.file.OctetsDisque()), mm.L("flux", "metriques"))
	b.Add("mirador_agent_tampon_disque_lots", float64(a.file.LotsDisque()), mm.L("flux", "metriques"))
	b.Add("mirador_agent_tampon_disque_max_octets", float64(a.file.QuotaDisque()), mm.L("flux", "metriques"))
	if a.logs != nil {
		b.Add("mirador_agent_tampon_disque_octets", float64(a.logs.file.OctetsDisque()), mm.L("flux", "logs"))
		b.Add("mirador_agent_tampon_disque_lots", float64(a.logs.file.LotsDisque()), mm.L("flux", "logs"))
		b.Add("mirador_agent_tampon_disque_max_octets", float64(a.logs.file.QuotaDisque()), mm.L("flux", "logs"))
	}

	if cpu, pic, ok := consommation(); ok {
		b.Add("mirador_agent_cpu_seconds_total", cpu)
		b.Add("mirador_agent_max_resident_memory_bytes", pic)
	}
	metrics.Read(a.interne.echant)
	if v := a.interne.echant[0].Value; v.Kind() == metrics.KindUint64 {
		b.Add("mirador_agent_go_heap_bytes", float64(v.Uint64()))
	}
	if v := a.interne.echant[1].Value; v.Kind() == metrics.KindUint64 {
		b.Add("mirador_agent_goroutines", float64(v.Uint64()))
	}

	for _, c := range a.collecteurs {
		nom := mm.L("collector", c.Nom())
		// Seulement ce qui sort de l'ordinaire (SPEC § 523) : ces deux séries
		// par collecteur faisaient une série sur sept de chaque agent.
		if d := a.duree[c.Nom()]; d >= collecteLente {
			b.Add("mirador_agent_collect_duration_seconds", d.Seconds(), nom)
		}
		if n := a.erreurs[c.Nom()]; n > 0 {
			b.Add("mirador_agent_collect_errors_total", float64(n), nom)
		}
	}
	lots, octets, jetes := a.file.Etat()
	b.Add("mirador_agent_queue_batches", float64(lots))
	b.Add("mirador_agent_queue_bytes", float64(octets))
	b.Add("mirador_agent_queue_dropped_total", float64(jetes))
	// Lots jetés sans envoi car trop vieux pour le serveur (revue du 29/11, A1).
	b.Add("mirador_agent_queue_expired_total", float64(a.file.Perimes()))
	b.Add("mirador_agent_send_total", float64(a.exp.Envoyes.Load()), mm.L("result", "ok"))
	b.Add("mirador_agent_send_total", float64(a.exp.Echecs.Load()), mm.L("result", "error"))
	b.Add("mirador_agent_send_total", float64(a.exp.Rejetes.Load()), mm.L("result", "rejected"))
	b.Add("mirador_agent_sent_bytes_total", float64(a.exp.OctetsEnvoy.Load()))
	if a.logs != nil {
		a.logs.metriques(b)
	}
	// Compte les points ajoutés jusqu'ici (+1 pour celui-ci).
	b.Add("mirador_agent_points", float64(b.Len()+1))
}

// File donne accès à la file (tests et arrêt propre).
func (a *Agent) File() *envoi.File { return a.file }

// Vider attend (au plus delai) que la file soit vide : utilisé à l'arrêt,
// pendant qu'Envoyer tourne encore. Serveur injoignable : on n'attend pas,
// Windows ne laisse que 5 s en tout pour s'arrêter et la file n'était pas
// gardée sur disque (SPEC § 625).
func (a *Agent) Vider(delai time.Duration) {
	fin := time.Now().Add(delai)
	for time.Now().Before(fin) {
		lots, _, _ := a.file.Etat()
		if a.exp.EnEchec() {
			lots = 0
		}
		if a.logs != nil && !a.logs.exp.EnEchec() {
			l, _, _ := a.logs.file.Etat()
			lots += l
		}
		if lots == 0 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// Sauver : à appeler APRÈS l'arrêt des envois (relecture du 21/11 : appelé
// pendant qu'un lot partait encore, ce lot était aussi écrit sur disque et
// renvoyé au démarrage suivant, en double). Ce qui reste en mémoire va sur
// le tampon disque (s'il est activé) et partira au prochain démarrage.
func (a *Agent) Sauver() {
	a.nonSauves += a.file.Sauver()
	if a.logs != nil {
		a.nonSauves += a.logs.file.Sauver()
	}
}

// AttendreFinEnvoi : après l'arrêt du contexte des envois, attend (au plus
// delai en tout) que les boucles d'envoi (métriques, logs) soient finies,
// pour appeler Sauver sans lot en cours d'envoi (revue du 29/11, A2). Vrai
// si elles le sont.
func (a *Agent) AttendreFinEnvoi(delai time.Duration) bool {
	fin := time.Now().Add(delai)
	ok := a.exp.Attendre(delai)
	if a.logs != nil {
		ok = a.logs.exp.Attendre(max(0, time.Until(fin))) && ok
	}
	return ok
}

// BilanArret : ce qui reste après Sauver (revue du 29/11, A7).
type BilanArret struct {
	DisqueMetriques, DisqueLogs int // lots gardés sur disque (partiront au prochain démarrage)
	// Perdus : lots restés en mémoire (sans tampon disque), plus ceux que
	// Sauver n'a pas pu écrire sur disque (revue du 17/12) : perdus.
	Perdus int
}

// Bilan : lots gardés sur disque et lots perdus, à l'arrêt (après Sauver).
func (a *Agent) Bilan() BilanArret {
	var b BilanArret
	b.DisqueMetriques = a.file.LotsDisque()
	b.Perdus, _, _ = a.file.Etat()
	b.Perdus += a.nonSauves
	if a.logs != nil {
		b.DisqueLogs = a.logs.file.LotsDisque()
		l, _, _ := a.logs.file.Etat()
		b.Perdus += l
	}
	return b
}

// TournerDisquesPVE : sur un nœud Proxmox, demande à l'assistant root un
// passage « disques » (léger) au rythme réglé (SPEC.md § 23.7), en touchant
// le fichier surveillé par mirador-agent-root.path. Sans cette unité, rien ne
// se passe : les disques des VM sont mesurés toutes les 15 min.
func TournerDisquesPVE(ctx context.Context, cfg config.Agent, journal *slog.Logger) {
	if cfg.FichierActualiser == "" || !collect.ProxmoxPresent(cfg.RacineSys) || cfg.ProxmoxDisques <= 0 {
		return
	}
	t := time.NewTicker(cfg.ProxmoxDisques)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			contenu := racine.ContenuDemandeDisques + " " + time.Now().UTC().Format(time.RFC3339) + "\n"
			if err := os.WriteFile(cfg.FichierActualiser, []byte(contenu), 0o600); err != nil {
				journal.Warn("demande de mesure des disques des VM impossible", "erreur", err)
			}
		}
	}
}
