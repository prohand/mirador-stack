// SPDX-License-Identifier: GPL-3.0-or-later

// Package ingestion reçoit les métriques et les logs des machines
// (SPEC.md § 16.4).
//
// Ordre des contrôles d'une requête, du moins cher au plus cher :
//
//  1. nombre de requêtes traitées en même temps (mémoire bornée) ;
//  2. débit par adresse IP, puis échecs d'authentification par IP ;
//  3. token (empreinte SHA-256, cache borné), et adresses autorisées de la machine ;
//  4. débit par machine ;
//  5. décodage borné (taille, séries, points, lignes) ;
//  6. horloge de la machine (corrigée ou refusée) ;
//  7. nom de la machine imposé (instance / host), quotas de séries et de lignes ;
//  8. écriture dans le stockage.
//
// Codes HTTP renvoyés (l'agent agit selon le code, SPEC.md § 15.2) :
// 204 reçu ; 400 lot invalide, abandonné ; 401 token refusé ; 403 adresse
// non autorisée pour ce token ; 413 trop gros ;
// 429 trop de requêtes ou quota de logs (Retry-After) ; 503 serveur occupé.
package ingestion

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"mirador-stack/internal/server/charge"
	"mirador-stack/internal/server/heuresure"
	essais "mirador-stack/internal/sondes"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/stockage"
	"mirador-stack/internal/server/texte"
	"mirador-stack/internal/server/traficweb"
	"mirador-stack/internal/server/web"
)

// Options de l'ingestion. Les valeurs nulles prennent les défauts.
type Options struct {
	DB        *sql.DB
	Metriques stockage.Metriques
	Logs      stockage.Logs
	Journal   *slog.Logger

	Decodage LimitesDecodage
	Lignes   LimitesLogs
	Series   LimitesSeries
	Horloge  LimitesHorloge

	MaxCorpsMetriques int64 // octets compressés
	MaxSimultanees    int   // requêtes décodées en même temps
	// Grand parc (SPEC § 141) : petites requêtes (config, battement, maj,
	// direct) et téléchargements de binaires ont leurs propres places, pour
	// ne pas prendre celles du décodage des métriques et des logs.
	MaxLegeres, MaxTelechargements int
	// SondesDe : noms des sondes confiées à un collecteur (SPEC § 318) ; nil :
	// pas de contrôle (tests).
	SondesDe        func(machine int64) map[string]bool
	RequetesMachine float64 // requêtes par seconde et par machine (rafale ×10)
	RequetesIP      float64 // requêtes par seconde et par IP (rafale ×4) ; plusieurs machines derrière un même NAT
	EchecsIP        float64 // échecs d'authentification par seconde et par IP (rafale 10)
	LignesMinute    int     // lignes de logs par minute et par machine (rafale : 1 minute)

	Maintenant func() time.Time // remplaçable dans les tests

	// ApresLignes : lignes de logs écrites (registre des motifs, SPEC § 52) ;
	// nil : rien. Appelé dans la requête : doit rester rapide.
	ApresLignes func([]stockage.Ligne)
	// LogsRegardes : une page de logs en direct est ouverte. nil : on ne sait
	// pas, les agents gardent leur rythme court (SPEC § 469).
	LogsRegardes func() bool

	// ApresMetriques : un lot de métriques d'une machine vient d'être rangé
	// (« Vérifier maintenant » : alertes réévaluées dès l'arrivée du
	// relevé, SPEC § 184) ; nil : rien. Appelé dans la requête : doit
	// rester rapide.
	ApresMetriques func(machine int64, t time.Time)

	// ApresSonde : essai d'une sonde d'un collecteur rangé, avec ses échecs de
	// suite (alertes réévaluées dès qu'elle tombe ou revient, SPEC § 523) ;
	// nil : rien. Même consigne : rapide.
	ApresSonde func(machine int64, sonde string, echecs int)

	// Flux : flux bloqués (SPEC § 135) lus dans les lignes reçues, avant
	// écriture ; renvoie les lignes à ranger (les comptages du collecteur
	// ne sont pas rangés). Les flux ne sont comptés qu'à l'appel de compter,
	// après une écriture réussie (un lot refusé sera renvoyé). nil : rien.
	Flux func(collecteur bool, lignes []stockage.Ligne) (garder []stockage.Ligne, compter func())
}

func (o *Options) completer() {
	if o.Decodage == (LimitesDecodage{}) {
		o.Decodage = LimitesDecodageDefaut()
	}
	if o.Lignes == (LimitesLogs{}) {
		o.Lignes = LimitesLogsDefaut()
	}
	if o.Series == (LimitesSeries{}) {
		o.Series = LimitesSeriesDefaut()
	}
	if o.Horloge == (LimitesHorloge{}) {
		o.Horloge = LimitesHorlogeDefaut()
	}
	if o.Horloge.Retard <= 0 {
		o.Horloge.Retard = LimitesHorlogeDefaut().Retard
	}
	defaut := func(v *float64, d float64) {
		if *v <= 0 {
			*v = d
		}
	}
	defaut(&o.RequetesMachine, 5)
	defaut(&o.RequetesIP, 50)
	defaut(&o.EchecsIP, 0.2)
	if o.MaxCorpsMetriques <= 0 {
		o.MaxCorpsMetriques = 4 << 20
	}
	if o.MaxSimultanees <= 0 {
		// Pire cas ~16 Mo par requête : 4 × 16 = 64 Mo au plus (budget 256 Mio).
		o.MaxSimultanees = 4
	}
	if o.MaxLegeres <= 0 {
		o.MaxLegeres = 16
	}
	if o.MaxTelechargements <= 0 {
		o.MaxTelechargements = 2
	}
	if o.LignesMinute <= 0 {
		// L'agent limite déjà à 200 lignes/s (SPEC § 15.2 quater) : le serveur
		// laisse un peu de marge et protège contre un agent modifié.
		o.LignesMinute = 15_000
	}
	if o.Maintenant == nil {
		o.Maintenant = heuresure.Maintenant
	}
	if o.Journal == nil {
		o.Journal = slog.New(slog.DiscardHandler)
	}
}

// Compteurs : métriques internes de l'ingestion (exposées en partie 7).
type Compteurs struct {
	Requetes, Refus400, Refus401, Refus403, Refus413, Refus429, Refus503 atomic.Uint64
	Series, Points, SeriesIgnorees, SeriesRefusees, PointsFuturs         atomic.Uint64
	SeriesHorsParc                                                       atomic.Uint64 // collecteur : équipement non rattaché
	SeriesReservees                                                      atomic.Uint64 // nom écrit par le serveur seul (reserves.go)
	PointsAnciens                                                        atomic.Uint64 // plus vieux que LimitesHorloge.Retard
	Lignes, LignesIgnorees, LignesRefusees                               atomic.Uint64
	HorlogeCorrigee, HorlogeRefusee                                      atomic.Uint64
}

// Ingestion : points d'entrée des machines.
type Ingestion struct {
	opt                               Options
	auth                              *Auth
	quotas                            *Quotas
	places, legeres, telech, installe *Places // décodage, petites requêtes, binaires (SPEC § 141)

	parIP, echecsIP, parMachine, lignes *Limiteur
	points, octetsLogs                  budget // SPEC § 303
	// revoques : refus des tokens connus mais révoqués (ou machine non
	// approuvée), par IP : budget à part de echecsIP (revue du 29/11, A6).
	revoques *Limiteur

	Compteurs Compteurs

	mu        sync.Mutex
	decalages map[int64]time.Duration // dernier décalage d'horloge mesuré par machine
	// recues : heure (secondes Unix) des dernières métriques écrites pour
	// chaque machine (règle AgentMuet au-delà de 24 h, SPEC § 45).
	recues map[int64]int64
	// recuesNom : même chose par nom (étiquette instance), équipements
	// relevés par un collecteur compris (« si les données disparaissent »,
	// SPEC § 46). Une entrée par machine du parc.
	recuesNom map[string]int64
	// lignesHote : lignes de logs reçues par hôte (host) depuis le démarrage
	// (courbes de volume des logs, SPEC § 18.20). 2 000 hôtes au plus.
	lignesHote map[string]uint64
	avertis    map[int64]time.Time // dernier avertissement de quota (journal)
	// refus : dernier envoi refusé par machine (token reconnu mais adresse,
	// empreinte ou lot refusés), montré sur la page de la machine. En
	// mémoire seulement (perdu au redémarrage), une entrée par machine.
	refus map[int64]Refus
	// ecartes : points écartés pour leur heure, par machine (revue du
	// 29/11, A4). Une entrée par machine qui en a envoyé (bornée par le
	// parc), retirée quand la machine disparaît (OublierMachines).
	ecartes map[int64]*pointsEcartes
	// refusJournal : dernière ligne « token refusé » par IP (une toutes les
	// 5 min au plus, revue du 29/11, A6). Bornée (maxRefusJournal).
	refusJournal map[string]*refusIP

	equipements cacheEquipements // équipements rattachés à chaque collecteur
}

// Nouvelle prépare l'ingestion.
func Nouvelle(opt Options) *Ingestion {
	opt.completer()
	const maxCles = 10_000
	lm := float64(opt.LignesMinute)
	return &Ingestion{
		opt:        opt,
		auth:       NouvelleAuth(opt.DB),
		quotas:     quotasDe(opt),
		places:     &Places{n: max(1, opt.MaxSimultanees), maxMachine: MaxDecodageMachine, toutesMethodes: true, attenteMachine: attentePlaceMachine},
		legeres:    &Places{n: max(1, opt.MaxLegeres), maxMachine: func(int) int { return placesLegeresMachine }, toutesMethodes: true},
		telech:     &Places{n: max(1, opt.MaxTelechargements), maxMachine: func(int) int { return 1 }, toutesMethodes: true},
		installe:   &Places{n: max(1, opt.MaxTelechargements), maxMachine: func(int) int { return 1 }, toutesMethodes: true},
		parIP:      NouveauLimiteur(opt.RequetesIP, opt.RequetesIP*4, maxCles),
		echecsIP:   NouveauLimiteur(opt.EchecsIP, 10, maxCles),
		revoques:   NouveauLimiteur(opt.EchecsIP, 10, maxCles),
		parMachine: NouveauLimiteur(opt.RequetesMachine, opt.RequetesMachine*10, maxCles),
		lignes:     NouveauLimiteur(lm/60, lm, maxCles),
		points: budget{agent: NouveauLimiteur(pointsSecondeAgent, pointsReserveAgent, maxCles),
			collecteur: NouveauLimiteur(pointsSecondeCollecteur, pointsReserveCollecteur, maxCles)},
		octetsLogs: budget{agent: NouveauLimiteur(lm/60*octetsParLigne, octetsReserveLogs, maxCles),
			collecteur: NouveauLimiteur(lm/60*octetsParLigne*logsCollecteurFois, octetsReserveLogs, maxCles)},
		decalages:  make(map[int64]time.Duration),
		recues:     make(map[int64]int64),
		recuesNom:  make(map[string]int64),
		lignesHote: make(map[string]uint64),
		avertis:    make(map[int64]time.Time),
		refus:      make(map[int64]Refus),
		ecartes:    make(map[int64]*pointsEcartes),
		// refusJournal : créée au premier refus.
	}
}

// Auth donne accès au cache des tokens (révocation : Oublier).
func (g *Ingestion) Auth() *Auth { return g.auth }

// Decalage renvoie le dernier décalage d'horloge mesuré pour une machine
// (servira à l'alerte « horloge décalée », étape 4).
func (g *Ingestion) Decalage(machine int64) (time.Duration, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	d, ok := g.decalages[machine]
	return d, ok
}

// DerniereReception : heure des dernières métriques reçues d'une machine
// depuis le démarrage du serveur (false si rien reçu depuis).
func (g *Ingestion) DerniereReception(machine int64) (int64, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t, ok := g.recues[machine]
	return t, ok
}

// Refus : dernier envoi refusé d'une machine dont le token est reconnu.
// Motif : texte FIXE (jamais tiré de la requête).
type Refus struct {
	T       int64  // secondes Unix
	Motif   string // « adresse non autorisée », « lot invalide »…
	Adresse string // adresse d'où venait l'envoi
}

// NoterRefus garde le dernier refus d'une machine connue.
func (g *Ingestion) NoterRefus(m Machine, motif string, adresse string) {
	if m.ID == 0 {
		return
	}
	g.mu.Lock()
	g.refus[m.ID] = Refus{T: g.opt.Maintenant().Unix(), Motif: motif, Adresse: adresse}
	g.mu.Unlock()
}

// DernierRefus : dernier envoi refusé d'une machine depuis le démarrage du
// serveur (false si aucun).
func (g *Ingestion) DernierRefus(machine int64) (Refus, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	r, ok := g.refus[machine]
	return r, ok
}

// DerniereDonneeNom : heure des dernières métriques reçues pour une machine
// ou un équipement, par nom, depuis le démarrage du serveur.
func (g *Ingestion) DerniereDonneeNom(nom string) (int64, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t, ok := g.recuesNom[nom]
	return t, ok
}

// ageRattrapage : un lot dont le point le plus récent est plus vieux est de
// l'arriéré. Plus que SilenceMin du moteur d'alertes (150 s) et que le décalage
// d'horloge toléré sans correction : une horloge un peu en retard ne fait pas
// passer une machine pour muette.
const ageRattrapage = 5 * time.Minute

// noterRecue (sous g.mu) : heure des dernières données d'une machine. Un lot
// d'arriéré compte pour l'heure de ses points, pas pour celle de son
// arrivée : pendant un long rattrapage, la machine passait pour à jour, et
// ses alertes en cours étaient annoncées finies faute de valeur récente
// (revue du 22/12, SPEC § 285).
func (g *Ingestion) noterRecue(nom string, dernier int64, maintenant time.Time) {
	t := maintenant.Unix()
	if d := time.UnixMilli(dernier); maintenant.Sub(d) >= ageRattrapage {
		t = max(d.Unix(), g.recuesNom[nom])
	}
	g.recuesNom[nom] = t
}

// Boucle : tâches de fond (écriture de vu_le, oubli des séries muettes,
// nettoyage des limiteurs), une fois par minute. Rend la main quand ctx est
// annulé, après une dernière écriture de vu_le.
func (g *Ingestion) Boucle(ctx context.Context) {
	t := time.NewTicker(intervalleVuLe)
	defer t.Stop()
	tours := 0
	for {
		select {
		case <-ctx.Done():
			fin, annuler := context.WithTimeout(context.Background(), 5*time.Second)
			defer annuler()
			if err := g.auth.EcrireVus(fin); err != nil {
				g.opt.Journal.Error("écriture de vu_le", "erreur", err)
			}
			return
		case <-t.C:
			if tours++; tours%60 == 0 {
				g.OublierMachines(ctx)
			}
			if err := g.auth.EcrireVus(ctx); err != nil {
				g.opt.Journal.Error("écriture de vu_le", "erreur", err)
			}
			maintenant := g.opt.Maintenant()
			g.quotas.Nettoyer(maintenant)
			for _, l := range []*Limiteur{g.parIP, g.echecsIP, g.revoques, g.parMachine, g.lignes,
				g.points.agent, g.points.collecteur, g.octetsLogs.agent, g.octetsLogs.collecteur} {
				l.Nettoyer(maintenant)
			}
			g.nettoyerRefusJournal(maintenant)
		}
	}
}

// OublierMachines : retire de la mémoire les machines supprimées ou
// renommées (relecture du 21/11 : leurs entrées restaient jusqu'au
// redémarrage). Appelé toutes les heures ; une erreur de lecture ne retire
// rien.
func (g *Ingestion) OublierMachines(ctx context.Context) {
	ids, noms, err := machinesConnues(ctx, g.opt.DB)
	if err != nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for id := range g.decalages {
		if !ids[id] {
			delete(g.decalages, id)
		}
	}
	for id := range g.recues {
		if !ids[id] {
			delete(g.recues, id)
		}
	}
	for id := range g.avertis {
		if !ids[id] {
			delete(g.avertis, id)
		}
	}
	for id := range g.refus {
		if !ids[id] {
			delete(g.refus, id)
		}
	}
	for id := range g.ecartes {
		if !ids[id] {
			delete(g.ecartes, id)
		}
	}
	for nom := range g.recuesNom {
		if !noms[nom] {
			delete(g.recuesNom, nom)
		}
	}
}

// machinesConnues : identifiants et noms des machines en base.
func machinesConnues(ctx context.Context, db *sql.DB) (map[int64]bool, map[string]bool, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, nom FROM machines`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	ids, noms := map[int64]bool{}, map[string]bool{}
	for rows.Next() {
		var id int64
		var nom string
		if err := rows.Scan(&id, &nom); err != nil {
			return nil, nil, err
		}
		ids[id], noms[nom] = true, true
	}
	return ids, noms, rows.Err()
}

// Routes ajoute les points d'entrée au routeur des agents.
func (g *Ingestion) Routes(m *http.ServeMux) {
	m.HandleFunc("POST "+protocole.CheminMetriques, g.metriques)
	m.HandleFunc("POST "+protocole.CheminLogs, g.logs)
	// Entrée InfluxDB v2 (Telegraf d'OPNsense, SPEC § 23.9) : adresse à
	// donner à Telegraf = https://<ingestion>/api/agent/v1/influx (Telegraf
	// ajoute /api/v2/write). Sous /api/agent/ : même bloc nginx.
	m.HandleFunc("POST "+protocole.CheminInflux+"/api/v2/write", g.influx)
	m.HandleFunc("GET "+protocole.CheminInflux+"/health", g.santeInflux)
	m.HandleFunc("GET "+protocole.CheminInflux+"/ping", g.santeInflux)
}

// influx : POST …/api/v2/write (line protocol, gzip accepté). Même accueil
// que les agents (token « Token … » ou « Bearer … », adresses, limites).
func (g *Ingestion) influx(w http.ResponseWriter, r *http.Request) {
	defer charge.Noter(charge.Mesures, time.Now())
	m, liberer, ok := g.Accueillir(w, r)
	if !ok {
		return
	}
	defer liberer()
	var compresse bool
	switch strings.ToLower(r.Header.Get("Content-Encoding")) {
	case "gzip":
		compresse = true
	case "", "identity":
	default:
		g.refuser(w, http.StatusBadRequest, "Content-Encoding : gzip ou rien", 0)
		return
	}
	maintenant := g.opt.Maintenant()
	corps, err := lireInflux(r.Body, compresse, r.URL.Query().Get("precision"), g.opt.Decodage, maintenant)
	if err != nil {
		g.erreurDecodage(w, m, err)
		return
	}
	g.Compteurs.SeriesIgnorees.Add(uint64(corps.ignorees)) // #nosec G115 -- compteur ≥ 0
	if !g.prendrePoints(w, m, corps.points, maintenant) {
		return
	}
	// Pas d'en-tête d'heure chez Telegraf : seuls les points trop loin dans
	// le futur sont écartés (rangement).
	rg := g.nouveauRangement(r.Context(), m, HeureBonne, 0, maintenant)
	if err := corps.lots(rg.lot); err != nil {
		rg.finir()
		if errors.Is(err, errStockage) {
			g.refuser(w, http.StatusServiceUnavailable, "stockage indisponible", 10)
		} else {
			g.erreurDecodage(w, m, err)
		}
		return
	}
	rg.finir()
	w.WriteHeader(http.StatusNoContent)
}

// santeInflux : GET …/health (et /ping), comme InfluxDB : certains clients
// vérifient la cible avant d'envoyer. Rien de secret, pas de token.
func (g *Ingestion) santeInflux(w http.ResponseWriter, r *http.Request) {
	if !g.parIP.Prendre(CleLimite(web.AdresseClient(r)), 1, g.opt.Maintenant()) {
		g.refuser(w, http.StatusTooManyRequests, "trop de requêtes", 1)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/ping") {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = io.WriteString(w, `{"name":"mirador","message":"ready for queries and writes","status":"pass","checks":[],"version":"2.7.0"}`+"\n")
}

// erreurHTTP : réponse courte, en texte, sans détail interne.
func erreurHTTP(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_, _ = io.WriteString(w, msg+"\n") // #nosec G705 -- texte brut (nosniff), messages fixes du serveur
}

func (g *Ingestion) refuser(w http.ResponseWriter, code int, msg string, attente int) {
	switch code {
	case http.StatusBadRequest:
		g.Compteurs.Refus400.Add(1)
	case http.StatusUnauthorized:
		g.Compteurs.Refus401.Add(1)
	case http.StatusForbidden:
		g.Compteurs.Refus403.Add(1)
	case http.StatusRequestEntityTooLarge:
		g.Compteurs.Refus413.Add(1)
	case http.StatusTooManyRequests:
		g.Compteurs.Refus429.Add(1)
	case http.StatusServiceUnavailable:
		g.Compteurs.Refus503.Add(1)
	}
	if attente > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(attente))
	}
	erreurHTTP(w, code, msg)
}

// Accueillir fait les contrôles 1 à 4 (aussi pour les autres points
// d'entrée des agents : configuration, battement, mises à jour). Si ok, l'appelant doit appeler
// liberer() à la fin.
func (g *Ingestion) Accueillir(w http.ResponseWriter, r *http.Request) (m Machine, liberer func(), ok bool) {
	return g.accueillir(w, r, g.places, 2)
}

// Dimensionner : plafonds d'après la taille du parc, à chaud (SPEC § 141).
func (g *Ingestion) Dimensionner(series, places, legeres, telechargements int, requetesIP float64) {
	g.quotas.ReglerTotal(series)
	g.places.Regler(places)
	g.legeres.Regler(legeres)
	g.telech.Regler(telechargements)
	g.installe.Regler(telechargements)
	g.parIP.Regler(requetesIP, requetesIP*4)
}

// AccueillirLeger : comme Accueillir, pour une petite requête (config,
// battement, maj, direct, événement) : places à part (SPEC § 141).
func (g *Ingestion) AccueillirLeger(w http.ResponseWriter, r *http.Request) (m Machine, liberer func(), ok bool) {
	return g.accueillir(w, r, g.legeres, 2)
}

// AccueillirTelechargement : binaire d'agent (~8 Mo, lent sur un WAN) :
// quelques places à part ; les autres agents réessaient plus tard, ce qui
// étale une mise à jour du parc en vagues (SPEC § 141).
func (g *Ingestion) AccueillirTelechargement(w http.ResponseWriter, r *http.Request) (m Machine, liberer func(), ok bool) {
	return g.accueillir(w, r, g.telech, 60)
}

// CleMachine : clé d'une machine dans les places par machine et la limite
// de débit par machine.
func CleMachine(id int64) string { return "m:" + strconv.FormatInt(id, 10) }

// PrendreTelechargement : une place de téléchargement de binaire pour une
// demande déjà authentifiée ailleurs (installation par jeton, SPEC
// § 18.19). cle : un seul téléchargement en cours par clé (CleMachine, ou
// une par jeton d'enrôlement). SPEC § 181 (revue du 10/12) : avant, ces
// téléchargements (10 min d'écriture permises) ne prenaient aucune place ;
// un jeton de déploiement fuité en ouvrait des centaines. Faux : la
// réponse (503) est déjà écrite.
// Places à part de celles des mises à jour (SPEC § 317) : des installations
// lentes n'empêchent plus le parc de se mettre à jour.
func (g *Ingestion) PrendreTelechargement(w http.ResponseWriter, cle string) (liberer func(), ok bool) {
	g.Compteurs.Requetes.Add(1)
	if !g.installe.Prendre() {
		g.refuser(w, http.StatusServiceUnavailable, "serveur occupé", 60)
		return nil, false
	}
	if !g.installe.PrendreMachine(cle) {
		g.installe.Rendre()
		g.refuser(w, http.StatusServiceUnavailable, "téléchargement déjà en cours pour ce jeton", 60)
		return nil, false
	}
	return func() {
		g.installe.RendreMachine(cle)
		g.installe.Rendre()
	}, true
}

func (g *Ingestion) accueillir(w http.ResponseWriter, r *http.Request, places *Places, attente int) (m Machine, liberer func(), ok bool) {
	g.Compteurs.Requetes.Add(1)
	if !places.Prendre() {
		g.refuser(w, http.StatusServiceUnavailable, "serveur occupé", attente)
		return m, nil, false
	}
	liberer = places.Rendre
	maintenant := g.opt.Maintenant()
	adresse := web.AdresseClient(r)
	ip := CleLimite(adresse) // IPv6 : le /64 entier (on ne contourne pas les limites en changeant d'adresse)
	if !g.parIP.Prendre(ip, 1, maintenant) {
		liberer()
		g.refuser(w, http.StatusTooManyRequests, "trop de requêtes", g.parIP.Attente(ip))
		return m, nil, false
	}
	token, present := extraireToken(r)
	var err error
	if present {
		m, err = g.auth.VerifierMachine(r.Context(), token, adresse, r.Header.Get(protocole.EnteteEmpreinte), HoteAppele(r), maintenant)
	}
	// Trop d'échecs récents depuis cette adresse : refus sans dire pourquoi.
	// Un token valable passe toujours (SPEC § 314) : avant, quelques essais
	// d'un voisin du même réseau bloquaient tous ses agents. Le débit par
	// adresse (parIP) protège la base.
	inconnu := !present || errors.Is(err, ErrEmpreinte) || errors.Is(err, ErrIP) || errors.Is(err, ErrToken)
	if inconnu && !g.echecsIP.Prendre(ip, 0, maintenant) {
		liberer()
		g.refuser(w, http.StatusTooManyRequests, "trop d'échecs d'authentification", g.echecsIP.Attente(ip))
		return m, nil, false
	}
	switch {
	case errors.Is(err, ErrEmpreinte):
		// Token lié à une machine et présenté par une autre : token copié,
		// ou machine réinstallée (à relier dans l'interface). Compté comme un échec.
		g.echecsIP.Prendre(ip, 1, maintenant)
		liberer()
		g.opt.Journal.Warn("token utilisé par une autre machine que celle à laquelle il est lié", "machine", m.Nom, "ip", ip)
		g.NoterRefus(m, "token lié à une autre machine", adresse.String())
		g.refuser(w, http.StatusForbidden, "token lié à une autre machine", 0)
		return m, nil, false
	case errors.Is(err, ErrIP):
		// Token valable depuis une autre adresse : token volé, ou machine
		// qui a changé d'IP (à corriger dans l'interface). Compté comme un échec.
		g.echecsIP.Prendre(ip, 1, maintenant)
		liberer()
		g.opt.Journal.Warn("token utilisé depuis une adresse non autorisée", "machine", m.Nom, "ip", ip)
		g.NoterRefus(m, "adresse non autorisée", adresse.String())
		g.refuser(w, http.StatusForbidden, "adresse non autorisée", 0)
		return m, nil, false
	case errors.Is(err, ErrTokenRevoque):
		// Revue du 29/11 (A6) : token connu mais révoqué (ou machine pas
		// encore approuvée) : un agent oublié, pas une tentative au hasard.
		// Il ne prend pas le budget d'échecs de l'IP (sinon quelques agents
		// révoqués derrière un NAT bloquaient les agents valides du site),
		// mais a son propre budget, par IP lui aussi. La force brute (tokens
		// inconnus) reste limitée comme avant : il faudrait deviner un token
		// existant pour profiter de ce budget.
		liberer()
		g.journaliserRefus(ip, "token révoqué ou machine non approuvée", maintenant)
		if !g.revoques.Prendre(ip, 1, maintenant) {
			g.refuser(w, http.StatusTooManyRequests, "trop d'échecs d'authentification", g.revoques.Attente(ip))
			return m, nil, false
		}
		g.refuser(w, http.StatusUnauthorized, "token refusé", 0)
		return m, nil, false
	case !present || errors.Is(err, ErrToken):
		g.echecsIP.Prendre(ip, 1, maintenant)
		liberer()
		g.journaliserRefus(ip, "token refusé", maintenant)
		// Texte fixe : le playbook deploy/ansible/mirador-changer-serveur.yml
		// le cherche pour reconnaître mirador (un proxy peut aussi dire 401).
		g.refuser(w, http.StatusUnauthorized, "token refusé", 0)
		return m, nil, false
	case err != nil:
		liberer()
		g.opt.Journal.Error("vérification du token", "erreur", err)
		g.refuser(w, http.StatusServiceUnavailable, "base indisponible", 5)
		return m, nil, false
	}
	cle := CleMachine(m.ID)
	if !g.parMachine.Prendre(cle, 1, maintenant) {
		liberer()
		g.refuser(w, http.StatusTooManyRequests, "trop de requêtes", g.parMachine.Attente(cle))
		return m, nil, false
	}
	// Places par machine (SPEC § 181 (revue du 10/12)) : un token volé qui
	// enverrait ses corps très lentement ne prend pas toutes les places.
	//   - décodage (métriques, logs) : 1 place par machine sur un petit
	//     parc (MaxDecodageMachine) ; une requête de la même machine attend
	//     au plus 2 s que la première finisse, SANS tenir de place pendant
	//     l'attente ;
	//   - petites requêtes : 4 en cours au plus, GET compris (SPEC § 317) ;
	//     la configuration gardée ouverte jusqu'à 45 s rend sa place
	//     pendant l'attente ;
	//   - téléchargements de binaires : 1 en cours par machine.
	if r.Method != http.MethodPost && !places.toutesMethodes {
		return m, liberer, true
	}
	if !places.PrendreMachine(cle) {
		if places.attenteMachine <= 0 {
			liberer()
			g.refuser(w, http.StatusServiceUnavailable, "trop de requêtes en cours pour cette machine", attente)
			return m, nil, false
		}
		liberer() // place commune rendue pendant l'attente
		if !places.AttendreMachine(r.Context(), cle, places.attenteMachine) {
			g.refuser(w, http.StatusServiceUnavailable, "trop de requêtes en cours pour cette machine", attente)
			return m, nil, false
		}
		if !places.Prendre() {
			places.RendreMachine(cle)
			g.refuser(w, http.StatusServiceUnavailable, "serveur occupé", attente)
			return m, nil, false
		}
	}
	if r.Method == http.MethodPost {
		// Le corps doit arriver en delaiLectureCorps (20 s).
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(delaiLectureCorps))
	}
	liberer = func() {
		places.RendreMachine(cle)
		places.Rendre()
	}
	return m, liberer, true
}

// Reverifier : le token de la requête est-il toujours valable, relu en base
// sans cache (revue du 28/11, B9) ? Pour une réponse rendue après une
// longue attente (configuration gardée ouverte jusqu'à 45 s) : machine
// révoquée, refusée ou token changé pendant l'attente → erreur (ErrToken,
// ErrIP, ErrEmpreinte, ou erreur de la base).
func (g *Ingestion) Reverifier(r *http.Request) (Machine, error) {
	token, present := extraireToken(r)
	if !present {
		return Machine{}, ErrToken
	}
	return g.auth.VerifierSansCache(r.Context(), token, web.AdresseClient(r), r.Header.Get(protocole.EnteteEmpreinte), g.opt.Maintenant())
}

// Voir accueillir (SPEC § 181 (revue du 10/12)) :
//   - placesLegeresMachine : petites requêtes en cours par machine ;
//   - attentePlaceMachine : attente d'une place de décodage de la même
//     machine (métriques et logs arrivés ensemble) ;
//   - delaiLectureCorps : temps donné au corps d'un envoi pour arriver
//     (30 s avant). Un lot fait ~50 à 100 Kio compressés : 20 s laissent
//     passer moins de 5 Ko/s ; le plus gros permis (4 Mio) demande
//     ~200 Ko/s.
//
// heurePlausible : au-delà, l'heure envoyée par la machine est refusée (horloge).
const (
	placesLegeresMachine = 4
	attentePlaceMachine  = 2 * time.Second
	delaiLectureCorps    = 20 * time.Second
	heurePlausible       = 10 * 365 * 24 * time.Hour
)

// CleLimite : l'adresse (IPv4) ou son /64 (IPv6), clé des limites par adresse.
func CleLimite(a netip.Addr) string {
	a = a.Unmap()
	if a.Is6() {
		if p, err := a.Prefix(64); err == nil {
			return p.String()
		}
	}
	return a.String()
}

// horloge lit l'en-tête X-Mirador-Heure (millisecondes Unix au moment de
// l'envoi) et décide. Sans en-tête (ancien agent, autre client) : rien à
// corriger, seuls les points trop loin dans le futur seront écartés.
func (g *Ingestion) horloge(r *http.Request, m Machine, maintenant time.Time) (Decision, time.Duration, bool) {
	v := r.Header.Get(protocole.EnteteHeure)
	if v == "" {
		return HeureBonne, 0, true
	}
	ms, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0, 0, false
	}
	heuresure.Noter(m.ID, time.UnixMilli(ms)) // aide à juger l'heure du serveur (SPEC § 625)
	dec, d := g.opt.Horloge.Juger(time.UnixMilli(ms), maintenant)
	// SPEC § 181 (revue du 10/12) : « -9223372036854775808 » débordait
	// (écart de -292 ans jugé « bon »). Une heure à plus de 10 ans de celle
	// du serveur est refusée comme une horloge trop décalée : 409, l'agent
	// garde son lot (une machine sans horloge matérielle démarre parfois en
	// 1970, avant NTP ; un 400 lui ferait jeter son tampon).
	if ms < maintenant.Add(-heurePlausible).UnixMilli() || ms > maintenant.Add(heurePlausible).UnixMilli() {
		dec = HeureRefuse
	}
	g.mu.Lock()
	g.decalages[m.ID] = d
	g.mu.Unlock()
	switch dec {
	case HeureCorrige:
		g.Compteurs.HorlogeCorrigee.Add(1)
	case HeureRefuse:
		g.Compteurs.HorlogeRefusee.Add(1)
		g.opt.Journal.Warn("horloge trop décalée, données refusées", "machine", m.Nom, "decalage", d.String())
	}
	return dec, d, true
}

func (g *Ingestion) metriques(w http.ResponseWriter, r *http.Request) {
	defer charge.Noter(charge.Mesures, time.Now())
	m, liberer, ok := g.Accueillir(w, r)
	if !ok {
		return
	}
	defer liberer()
	if ce := r.Header.Get("Content-Encoding"); ce != "snappy" {
		g.refuser(w, http.StatusBadRequest, "Content-Encoding: snappy attendu", 0)
		return
	}
	corps, err := io.ReadAll(io.LimitReader(r.Body, g.opt.MaxCorpsMetriques+1))
	if err != nil {
		g.erreurLecture(w, err)
		return
	}
	if int64(len(corps)) > g.opt.MaxCorpsMetriques {
		g.refuser(w, http.StatusRequestEntityTooLarge, "requête trop grosse", 0)
		return
	}
	maintenant := g.opt.Maintenant()
	dec, d, ok := g.horloge(r, m, maintenant)
	if !ok {
		g.refuser(w, http.StatusBadRequest, protocole.EnteteHeure+" invalide", 0)
		return
	}
	if dec == HeureRefuse {
		// 409 et non 400 (relecture du 21/11) : le lot est bon, c'est l'heure
		// d'envoi qui est fausse ; l'agent le garde et réessaie (un 400
		// faisait jeter tout le tampon d'un coup au démarrage d'une machine
		// sans horloge matérielle, avant NTP).
		g.refuser(w, http.StatusConflict, "horloge de la machine trop décalée : "+d.Round(time.Second).String(), 0)
		return
	}
	series, ignorees, err := DecoderRemoteWrite(corps, g.opt.Decodage)
	if err != nil {
		g.erreurDecodage(w, m, err)
		return
	}
	g.Compteurs.SeriesIgnorees.Add(uint64(ignorees)) // #nosec G115 -- compteur ≥ 0
	g.ranger(w, r, m, series, dec, d, maintenant)
}

// ranger : fin des métriques d'un agent (remote write), puis 204.
func (g *Ingestion) ranger(w http.ResponseWriter, r *http.Request, m Machine, series []stockage.Serie, dec Decision, d time.Duration, maintenant time.Time) {
	recus := 0
	for i := range series {
		recus += len(series[i].Points)
	}
	if !g.prendrePoints(w, m, recus, maintenant) {
		return
	}
	rg := g.nouveauRangement(r.Context(), m, dec, d, maintenant)
	err := rg.lot(series)
	rg.finir()
	if err != nil {
		g.refuser(w, http.StatusServiceUnavailable, "stockage indisponible", 10)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// prendrePoints : budget de points de la machine (SPEC § 303). Vide : 429,
// l'agent garde le lot.
func (g *Ingestion) prendrePoints(w http.ResponseWriter, m Machine, recus int, maintenant time.Time) bool {
	cle := CleMachine(m.ID)
	b := g.points.de(m)
	if recus == 0 || b.Prendre(cle, float64(recus), maintenant) {
		return true
	}
	g.avertirQuota(m, "budget de points de métriques dépassé", recus)
	g.refuser(w, http.StatusTooManyRequests, "quota de points dépassé", min(b.Attente(cle), attenteBudgetMax))
	return false
}

// errStockage : écriture des métriques en échec (déjà notée au journal).
var errStockage = errors.New("stockage indisponible")

// rangement : fin commune des métriques (remote write et InfluxDB), pour une
// requête, en un ou plusieurs lots : points sans heure, trop loin dans le futur
// ou trop anciens écartés, noms réservés au serveur refusés, nom (et site,
// type, groupe) imposés, quotas, écriture.
type rangement struct {
	g                                                                     *Ingestion
	ctx                                                                   context.Context
	m                                                                     Machine
	eqs                                                                   map[string]Equipement
	dec                                                                   Decision
	d                                                                     time.Duration
	maintenant                                                            time.Time
	limiteFutur, limitePasse                                              int64
	series, points, futurs, anciens, horsParc, reserves, refusees, serres int
	vusEq                                                                 map[string]int64 // équipements pour lesquels des points sont arrivés → point le plus récent (ms)
	dernier                                                               int64            // point le plus récent de la requête (ms)
	adresses                                                              *string          // réglage « Adresses des clients », lu au premier besoin
	sondes                                                                []sondeRecue     // essais des sondes de ce lot (ApresSonde)
}

// sondeRecue : échecs de suite d'une sonde de collecteur.
type sondeRecue struct {
	nom    string
	echecs int
}

// adresseClient : l'adresse d'un visiteur suit le réglage du serveur, même
// quand l'agent n'a pas encore relu le sien (SPEC § 313, comme le § 230.2).
func (rg *rangement) adresseClient(s *stockage.Serie) {
	if rg.adresses == nil {
		mode := traficweb.AdressesAucune // réglage illisible : rien gardé
		if r, err := traficweb.Lire(rg.ctx, rg.g.opt.DB); err == nil {
			mode = r.Adresses
		}
		rg.adresses = &mode
	}
	if v := s.Valeur("adresse"); v != "" {
		s.Remplacer("adresse", cmp.Or(traficweb.ClientSelon(*rg.adresses, v), "-"))
	}
}

func (g *Ingestion) nouveauRangement(ctx context.Context, m Machine, dec Decision, d time.Duration, maintenant time.Time) *rangement {
	rg := &rangement{g: g, ctx: ctx, m: m, dec: dec, d: d, maintenant: maintenant, vusEq: map[string]int64{},
		limiteFutur: maintenant.Add(g.opt.Horloge.Maximum).UnixMilli(),
		// Points plus vieux que la fenêtre de retard du stockage : la base les
		// refuserait, mais la machine passerait pour « vue » (dernière
		// réception, règle AgentMuet) sans qu'aucun point ne soit rangé.
		limitePasse: maintenant.Add(-g.opt.Horloge.Retard).UnixMilli()}
	if m.Type == "collecteur" {
		rg.eqs = g.equipementsDe(ctx, m.ID, maintenant)
	}
	return rg
}

// lot trie et écrit une partie des séries de la requête.
func (rg *rangement) lot(series []stockage.Serie) error {
	// Équipements de ce lot : « vus » seulement si l'écriture réussit (revue
	// du 02/01 : avec un disque plein, ils restaient vus sans une donnée).
	vus := map[string]int64{}
	noterVus := func() {
		for eq, t := range vus {
			rg.vusEq[eq] = max(rg.vusEq[eq], t)
		}
	}
	for i := range series {
		s := &series[i]
		// Nom écrit par le serveur seul (revue du 28/11, H1) : refusé.
		if refuse(rg.m, s.Valeur("__name__")) {
			rg.reserves++
			s.Points = s.Points[:0]
			continue
		}
		// Étiquettes sur une ligne, sans séquence de terminal (SPEC § 320).
		for j := range s.Labels {
			if l := &s.Labels[j]; texte.Controles(l.Valeur) {
				l.Valeur = texte.Ligne(l.Valeur, 0)
			}
		}
		if s.Valeur("__name__") == traficweb.SerieBalayage {
			rg.adresseClient(s)
		}
		if rg.dec == HeureCorrige {
			for j := range s.Points {
				s.Points[j].T -= rg.d.Milliseconds()
			}
		}
		// Points sans heure, trop loin dans le futur ou trop anciens : écartés.
		gardes := s.Points[:0]
		for _, p := range s.Points {
			if p.T <= 0 || p.T > rg.limiteFutur {
				rg.futurs++
				continue
			}
			if p.T < rg.limitePasse {
				rg.anciens++
				continue
			}
			gardes = append(gardes, p)
		}
		s.Points = gardes
		// Nom imposé : la machine elle-même, ou (collecteur) un équipement
		// qui lui est rattaché ; sinon la série est écartée et comptée.
		eq, ok := etiqueterSerie(rg.m, rg.eqs, s)
		if !ok {
			rg.horsParc++
			s.Points = s.Points[:0]
			continue
		}
		for _, p := range s.Points {
			rg.dernier = max(rg.dernier, p.T)
			if eq != "" {
				vus[eq] = max(vus[eq], p.T)
			}
		}
	}
	series, refusees, serres := rg.g.quotas.filtrer(rg.m.ID, rg.m.Type == "collecteur", sansSeriesVides(series), rg.maintenant)
	rg.refusees += refusees
	rg.serres += serres
	if len(series) == 0 {
		noterVus()
		return nil
	}
	points := 0 // seulement ceux qui sont écrits
	for i := range series {
		points += len(series[i].Points)
	}
	if err := rg.g.opt.Metriques.Ecrire(rg.ctx, series); err != nil {
		rg.g.opt.Journal.Error("écriture des métriques", "machine", rg.m.Nom, "erreur", err)
		return errStockage
	}
	noterVus()
	rg.series += len(series)
	rg.points += points
	if rg.g.opt.ApresSonde != nil && rg.m.Type == "collecteur" {
		for i := range series {
			s := &series[i]
			if s.Valeur("__name__") != essais.SerieEchecsSuite || s.Valeur("job") != "sondes" {
				continue
			}
			if n := s.Points[len(s.Points)-1].V; n >= 0 && n <= 1e6 { // NaN compris : ignoré
				rg.sondes = append(rg.sondes, sondeRecue{s.Valeur("sonde"), int(n)})
			}
		}
	}
	return nil
}

// finir : compteurs, avertissements et « vue à » de la requête.
func (rg *rangement) finir() {
	g, m, maintenant := rg.g, rg.m, rg.maintenant
	for eq := range rg.vusEq {
		g.auth.NoterVuEquipement(eq, maintenant.Unix())
	}
	if rg.horsParc > 0 {
		g.Compteurs.SeriesHorsParc.Add(uint64(rg.horsParc)) // #nosec G115 -- compteur ≥ 0
		g.avertirQuota(m, "séries d'un équipement non rattaché à ce collecteur", rg.horsParc)
	}
	if rg.reserves > 0 {
		g.Compteurs.SeriesReservees.Add(uint64(rg.reserves)) // #nosec G115 -- compteur ≥ 0
		g.avertirQuota(m, "séries au nom réservé au serveur refusées (mirador_*)", rg.reserves)
	}
	g.Compteurs.PointsAnciens.Add(uint64(rg.anciens)) // #nosec G115 -- compteur ≥ 0
	g.Compteurs.PointsFuturs.Add(uint64(rg.futurs))   // #nosec G115 -- compteur ≥ 0
	if rg.futurs+rg.anciens > 0 {
		g.noterEcartes(m, rg.futurs, rg.anciens, maintenant)
	}
	g.Compteurs.SeriesRefusees.Add(uint64(rg.refusees)) // #nosec G115 -- compteur ≥ 0
	if rg.refusees > 0 {
		g.avertirQuota(m, "séries refusées (quota ou cardinalité)", rg.refusees)
	}
	if rg.serres > 0 {
		g.avertirQuota(m, "points écartés : plus d'un par seconde pour une même série", rg.serres)
	}
	if rg.series > 0 {
		g.mu.Lock()
		g.recues[m.ID] = maintenant.Unix()
		g.noterRecue(m.Nom, rg.dernier, maintenant) // la machine (ou le collecteur) elle-même
		for eq, t := range rg.vusEq {
			g.noterRecue(eq, t, maintenant)
		}
		g.mu.Unlock()
		if g.opt.ApresMetriques != nil {
			g.opt.ApresMetriques(m.ID, maintenant)
		}
		for _, x := range rg.sondes {
			g.opt.ApresSonde(m.ID, x.nom, x.echecs)
		}
	}
	g.Compteurs.Series.Add(uint64(rg.series)) // #nosec G115 -- compteur ≥ 0
	g.Compteurs.Points.Add(uint64(rg.points)) // #nosec G115 -- compteur ≥ 0
}

func sansSeriesVides(series []stockage.Serie) []stockage.Serie {
	out := series[:0]
	for _, s := range series {
		if len(s.Points) > 0 {
			out = append(out, s)
		}
	}
	return out
}

func (g *Ingestion) logs(w http.ResponseWriter, r *http.Request) {
	defer charge.Noter(charge.Logs, time.Now())
	m, liberer, ok := g.Accueillir(w, r)
	if !ok {
		return
	}
	defer liberer()
	var compresse bool
	switch strings.ToLower(r.Header.Get("Content-Encoding")) {
	case "gzip":
		compresse = true
	case "", "identity":
	default:
		g.refuser(w, http.StatusBadRequest, "Content-Encoding: gzip attendu", 0)
		return
	}
	maintenant := g.opt.Maintenant()
	dec, d, ok := g.horloge(r, m, maintenant)
	if !ok {
		g.refuser(w, http.StatusBadRequest, protocole.EnteteHeure+" invalide", 0)
		return
	}
	if dec == HeureRefuse {
		// 409 et non 400 (relecture du 21/11) : le lot est bon, c'est l'heure
		// d'envoi qui est fausse ; l'agent le garde et réessaie (un 400
		// faisait jeter tout le tampon d'un coup au démarrage d'une machine
		// sans horloge matérielle, avant NTP).
		g.refuser(w, http.StatusConflict, "horloge de la machine trop décalée : "+d.Round(time.Second).String(), 0)
		return
	}
	lignes, ignorees, err := DecoderJsonline(r.Body, compresse, g.opt.Lignes, maintenant)
	if err != nil {
		g.erreurDecodage(w, m, err)
		return
	}
	g.Compteurs.LignesIgnorees.Add(uint64(ignorees)) // #nosec G115 -- compteur ≥ 0
	cle := CleMachine(m.ID)
	if len(lignes) > 0 && !g.lignes.Prendre(cle, float64(len(lignes)), maintenant) {
		// Quota de logs dépassé : 429, l'agent garde le lot et réessaie plus
		// tard (sa file est bornée : en cas de déluge durable, il jette les
		// plus anciens lots, rien ne déborde côté serveur).
		g.Compteurs.LignesRefusees.Add(uint64(len(lignes)))
		g.avertirQuota(m, "quota de lignes de logs par minute dépassé", 0)
		g.refuser(w, http.StatusTooManyRequests, "quota de logs dépassé", g.lignes.Attente(cle))
		return
	}
	// Budget de texte (SPEC § 303) : le stockage est partagé, une seule
	// machine ne doit pas pousser dehors les logs des autres.
	if b, n := g.octetsLogs.de(m), octetsLignes(lignes); n > 0 && !b.Prendre(cle, float64(n), maintenant) {
		g.Compteurs.LignesRefusees.Add(uint64(len(lignes)))
		g.avertirQuota(m, "budget de texte de logs dépassé (octets)", n)
		g.refuser(w, http.StatusTooManyRequests, "quota de logs dépassé", min(b.Attente(cle), attenteBudgetMax))
		return
	}
	limiteFutur := maintenant.Add(g.opt.Horloge.Maximum).UnixMilli()
	limitePasse := maintenant.Add(-g.opt.Horloge.Retard).UnixMilli()
	var eqs map[string]Equipement
	if m.Type == "collecteur" {
		eqs = g.equipementsDe(r.Context(), m.ID, maintenant)
	}
	for i := range lignes {
		l := &lignes[i]
		if dec == HeureCorrige {
			l.T -= d.Milliseconds()
		}
		if l.T <= 0 || l.T > limiteFutur {
			l.T = maintenant.UnixMilli() // un log reste utile : heure de réception
		} else if g.opt.Horloge.Retard > 0 && l.T < limitePasse {
			// Trop ancien, comme pour les métriques : rangé à l'heure de
			// réception, l'heure annoncée est gardée (SPEC § 320).
			l.Champs["heure_annoncee"] = time.UnixMilli(l.T).UTC().Format(time.RFC3339)
			l.T = maintenant.UnixMilli()
		}
		etiqueterLigne(m, eqs, l.Champs)
		// Docker ne donne pas de niveau : deviné d'après le message (SPEC § 247).
		if l.Champs["job"] == "docker" && l.Champs["level"] == "" {
			if n := niveauDocker(l.Msg); n != "" {
				l.Champs["level"] = n
			}
		}
	}
	compterFlux := func() {}
	if g.opt.Flux != nil {
		lignes, compterFlux = g.opt.Flux(m.Type == "collecteur", lignes)
	}
	if len(lignes) > 0 {
		if err := g.opt.Logs.Ecrire(r.Context(), lignes); err != nil {
			g.opt.Journal.Error("écriture des logs", "machine", m.Nom, "erreur", err)
			g.refuser(w, http.StatusServiceUnavailable, "stockage indisponible", 10)
			return // flux pas comptés : l'agent renverra le lot
		}
		if g.opt.ApresLignes != nil {
			g.opt.ApresLignes(lignes)
		}
	}
	compterFlux()
	g.Compteurs.Lignes.Add(uint64(len(lignes)))
	g.compterLignes(lignes)
	if g.opt.LogsRegardes != nil && !g.opt.LogsRegardes() {
		w.Header().Set(protocole.EnteteLogsAttente, attenteLogs)
	}
	w.WriteHeader(http.StatusNoContent)
}

// attenteLogs : secondes entre deux envois de logs ordinaires quand personne ne
// les regarde en direct (SPEC § 469).
const attenteLogs = "10"

// attenteBudgetMax : attente conseillée au plus (secondes) quand un budget
// est vide.
const attenteBudgetMax = 60

// maxHotesCompteurs : au-delà, les hôtes nouveaux comptent dans « autres »
// (un collecteur mal réglé ne peut pas faire grossir la mémoire).
const maxHotesCompteurs = 2000

func (g *Ingestion) compterLignes(lignes []stockage.Ligne) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for i := range lignes {
		h := lignes[i].Champs["host"]
		if _, ok := g.lignesHote[h]; !ok && len(g.lignesHote) >= maxHotesCompteurs {
			h = "autres"
		}
		g.lignesHote[h]++
	}
}

// LignesParHote : lignes reçues par hôte depuis le démarrage (copie).
func (g *Ingestion) LignesParHote() map[string]uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make(map[string]uint64, len(g.lignesHote))
	for h, n := range g.lignesHote {
		out[h] = n
	}
	return out
}

// erreurLecture : corps coupé ou trop gros (limite globale du routeur).
func (g *Ingestion) erreurLecture(w http.ResponseWriter, err error) {
	var trop *http.MaxBytesError
	if errors.As(err, &trop) {
		g.refuser(w, http.StatusRequestEntityTooLarge, "requête trop grosse", 0)
		return
	}
	g.refuser(w, http.StatusBadRequest, "lecture de la requête impossible", 0)
}

func (g *Ingestion) erreurDecodage(w http.ResponseWriter, m Machine, err error) {
	var trop *http.MaxBytesError
	switch {
	case errors.Is(err, ErrTropGros), errors.As(err, &trop):
		g.NoterRefus(m, "envoi trop gros", "")
		g.refuser(w, http.StatusRequestEntityTooLarge, "requête trop grosse", 0)
	default:
		g.NoterRefus(m, "lot invalide (format)", "")
		// Une ligne toutes les 5 min par machine, erreur coupée (SPEC § 320).
		if g.peutAvertir(m) {
			g.opt.Journal.Warn("lot invalide", "machine", m.Nom, "erreur", texte.Ligne(err.Error(), 200))
		}
		g.refuser(w, http.StatusBadRequest, "lot invalide", 0)
	}
}

// avertirQuota écrit au plus un avertissement toutes les 5 minutes par
// machine. msg : texte FIXE (jamais tiré de la requête) ; le nombre à part.
func (g *Ingestion) avertirQuota(m Machine, msg string, nombre int) {
	if !g.peutAvertir(m) {
		return
	}
	g.opt.Journal.Warn(msg, "machine", m.Nom, "nombre", nombre, "series_actives", g.quotas.Actives(m.ID))
}

// --- Points écartés pour leur heure, par machine (revue du 29/11, A4) ------------

// pointsEcartes : compteurs d'une machine depuis le démarrage du serveur.
// L'agent reçoit 204 (le reste du lot est bon) : sans ces compteurs, une
// horloge en avance ou un rattrapage de plus de 24 h ne se voyaient pas.
type pointsEcartes struct {
	futurs, anciens uint64
	// Dernière ligne écrite au journal et compteurs à ce moment-là : la
	// ligne suivante donne ce qui a été écarté depuis.
	avis                    time.Time
	futursAvis, anciensAvis uint64
}

// intervalleAvisEcartes : au plus une ligne au journal par machine.
const intervalleAvisEcartes = 5 * time.Minute

// noterEcartes compte les points écartés d'un lot et écrit au plus une
// ligne toutes les 5 minutes par machine, avec le nombre et la raison.
// Compteur à part de avertirQuota : son minuteur, commun aux autres
// avertissements, aurait caché l'un ou l'autre.
func (g *Ingestion) noterEcartes(m Machine, futurs, anciens int, maintenant time.Time) {
	g.mu.Lock()
	e := g.ecartes[m.ID]
	if e == nil {
		e = &pointsEcartes{}
		g.ecartes[m.ID] = e
	}
	e.futurs += uint64(futurs)   // #nosec G115 -- compteur ≥ 0
	e.anciens += uint64(anciens) // #nosec G115 -- compteur ≥ 0
	if !e.avis.IsZero() && maintenant.Sub(e.avis) < intervalleAvisEcartes {
		g.mu.Unlock()
		return
	}
	df, da := e.futurs-e.futursAvis, e.anciens-e.anciensAvis
	e.avis, e.futursAvis, e.anciensAvis = maintenant, e.futurs, e.anciens
	g.mu.Unlock()
	// Textes fixes ; raisons : « futur » (sans heure, ou plus loin dans le
	// futur que la tolérance : horloge en avance) et « ancien » (plus vieux
	// que la fenêtre de retard : rattrapage trop tardif).
	g.opt.Journal.Warn("points écartés pour leur heure (réponse 204, rien n'est réessayé)", "machine", m.Nom,
		"futur", df, "ancien", da, "tolerance_futur", g.opt.Horloge.Maximum.String(), "retard_max", g.opt.Horloge.Retard.String())
}

// PointsEcartes : points écartés pour leur heure depuis le démarrage du
// serveur, pour une machine : futurs (sans heure, ou trop loin dans le
// futur) et anciens (plus vieux que la fenêtre de retard). Zéro pour une
// machine inconnue ou qui n'en a jamais envoyé.
func (g *Ingestion) PointsEcartes(machineID int64) (futurs, anciens uint64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if e := g.ecartes[machineID]; e != nil {
		return e.futurs, e.anciens
	}
	return 0, 0
}

// --- Journal des tokens refusés (revue du 29/11, A6) ----------------------------

// refusIP : dernière ligne écrite pour une IP, et refus depuis.
type refusIP struct {
	t time.Time
	n int // refus non écrits depuis cette ligne
}

// maxRefusJournal : IP suivies au plus (une avalanche d'adresses vide la
// table au lieu de la faire grossir ; au pire, une ligne de plus par IP).
const maxRefusJournal = 10_000

// journaliserRefus : au plus une ligne toutes les 5 min par IP (avant :
// une par requête, ~2 400 lignes par jour pour un seul agent révoqué),
// avec le nombre de refus depuis la ligne précédente. motif : texte FIXE.
func (g *Ingestion) journaliserRefus(ip, motif string, maintenant time.Time) {
	g.mu.Lock()
	if g.refusJournal == nil {
		g.refusJournal = make(map[string]*refusIP)
	}
	r := g.refusJournal[ip]
	if r != nil && maintenant.Sub(r.t) < 5*time.Minute {
		r.n++
		g.mu.Unlock()
		return
	}
	n := 1
	if r != nil {
		n = r.n + 1
	}
	if r == nil && len(g.refusJournal) >= maxRefusJournal {
		clear(g.refusJournal)
	}
	g.refusJournal[ip] = &refusIP{t: maintenant}
	g.mu.Unlock()
	g.opt.Journal.Warn(motif, "ip", ip, "refus_depuis_derniere_ligne", n)
}

// nettoyerRefusJournal : oublie les IP sans ligne depuis plus d'une heure
// (gardées jusque-là pour compter les refus non écrits dans la ligne
// suivante ; au-delà, le compte repart de 1).
func (g *Ingestion) nettoyerRefusJournal(maintenant time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for ip, r := range g.refusJournal {
		if maintenant.Sub(r.t) >= time.Hour {
			delete(g.refusJournal, ip)
		}
	}
}

// peutAvertir : pas de ligne au journal pour cette machine depuis 5 min.
func (g *Ingestion) peutAvertir(m Machine) bool {
	maintenant := g.opt.Maintenant()
	g.mu.Lock()
	defer g.mu.Unlock()
	if maintenant.Sub(g.avertis[m.ID]) < 5*time.Minute {
		return false
	}
	g.avertis[m.ID] = maintenant
	return true
}
