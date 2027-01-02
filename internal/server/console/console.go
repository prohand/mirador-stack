// SPDX-License-Identifier: GPL-3.0-or-later

// Package console : l'interface web de mirador-server (étape 5, SPEC § 18).
//
// Rendu côté serveur (html/template, échappement automatique), un peu de
// JavaScript sans framework, fichiers statiques embarqués et compressés.
// Chaque requête passe, dans l'ordre :
//
//  1. la liste d'adresses autorisées (réglage « Sécurité ») ;
//  2. les fichiers statiques (publics : la page de connexion en a besoin) ;
//  3. le contrôle d'origine (requêtes d'un autre site refusées) ;
//  4. la session (mot de passe + 2FA) et le jeton CSRF pour toute écriture ;
//  5. le rôle (lecture seule ou admin).
package console

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"mirador-stack/internal/gardien"
	"mirador-stack/internal/i18n"
	"mirador-stack/internal/marche"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/direct"
	"mirador-stack/internal/server/heuresure"
	"mirador-stack/internal/server/modeles"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/prometheus/storage"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/annonces"
	"mirador-stack/internal/server/attaques"
	"mirador-stack/internal/server/crowdsec"
	"mirador-stack/internal/server/dnspublic"
	"mirador-stack/internal/server/domaines"
	"mirador-stack/internal/server/entrants"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/fluxbloques"
	"mirador-stack/internal/server/geoip"
	"mirador-stack/internal/server/imagesdocker"
	"mirador-stack/internal/server/ingestion"
	"mirador-stack/internal/server/logalertes"
	"mirador-stack/internal/server/malveillants"
	"mirador-stack/internal/server/messagerie"
	"mirador-stack/internal/server/motifs"
	"mirador-stack/internal/server/notif"
	"mirador-stack/internal/server/pangolin"
	"mirador-stack/internal/server/portsinternet"
	"mirador-stack/internal/server/rapportsmail"
	"mirador-stack/internal/server/stockage/journaux"
	"mirador-stack/internal/server/stockage/metriques"
	"mirador-stack/internal/server/trafic"
	"mirador-stack/internal/server/transparence"
	"mirador-stack/internal/server/web"
)

// Options : ce dont l'interface a besoin. Les moteurs peuvent être nil
// (tests) : les pages concernées l'indiquent au lieu de planter.
// Habitudes : habitude d'une machine pour une mesure aux instants x
// (SPEC § 190) ; nil, nil si elle n'est pas connue.
type Habitudes interface {
	Bande(instance, mesure string, x []int64) (bas, haut []*float64)
}

type Options struct {
	// Redimensionner : applique tout de suite une nouvelle taille du parc
	// (plafonds du serveur, SPEC § 141). Nil : appliquée au prochain tour.
	Redimensionner func()
	Gardien        *gardien.Gardien      // erreurs rattrapées (SPEC § 552) ; nil : rien à montrer
	Arrets         func() []marche.Arret // arrêts de Mirador (SPEC § 553), le plus récent d'abord ; nil : rien
	DB             *sql.DB
	Cle            []byte // clé des secrets (2FA chiffrée en base)
	Journal        *slog.Logger
	Version        string
	Debut          time.Time
	Donnees        string // dossier des données (sauvegardes, versions)
	Alertes        *alertes.Moteur
	Attaques       *attaques.Direct // grand écran (SPEC § 510) ; nil : seulement les blocages
	Aiguilleur     *notif.Aiguilleur
	Postier        *notif.Postier
	Metriques      *metriques.Moteur
	Logs           *journaux.Moteur
	// OublierChangements : le suivi des changements relit son état après
	// la suppression d'une machine (SPEC § 230.2). Nil : rien.
	OublierChangements func()
	Ingestion          *ingestion.Ingestion
	// Annonces : pages prévenues des changements (SPEC § 524) ; nil : les pages
	// se rechargent seulement à leur rythme.
	Annonces *annonces.Centre
	// Direct : relevés « en direct » des machines (SPEC § 97) ; nil : pas de direct.
	Direct *direct.Hub
	Motifs *motifs.Registre  // motifs des logs : « vu la 1re fois », « nouveau » (SPEC § 52)
	Flux   *fluxbloques.Flux // flux bloqués par les pare-feu (SPEC § 135) ; nil : page vide
	GeoIP  *geoip.Base       // pays des adresses (peut être nil)
	// Reseaux : hébergeur ou fournisseur d'accès des adresses (peut être nil).
	Reseaux *geoip.Base
	// CVEDemander : tour des failles des mises à jour (OSV.dev) dans la
	// minute (SPEC § 248.7) ; nil : rien.
	CVEDemander func()
	// Malveillants : listes publiques d'adresses (SPEC § 356) ; LogAlertes :
	// alertes sur les logs (SPEC § 354). Peuvent être nil.
	Malveillants *malveillants.Liste
	LogAlertes   *logalertes.Suivi
	// PortsInternet : ports vus d'Internet (SPEC § 367) ; nil : pas de test.
	PortsInternet *portsinternet.Suivi
	// DNSPublic : listes noires, SPF, DKIM et DMARC (SPEC § 372 et 373).
	DNSPublic *dnspublic.Suivi
	// Domaines : dates et bureaux d'enregistrement (SPEC § 470) ; peut être nil.
	Domaines *domaines.Suivi
	// Certificats : certificats publics de vos domaines (SPEC § 395) ; Images :
	// versions plus récentes des images Docker (§ 400). Peuvent être nil.
	Certificats *transparence.Suivi
	Images      *imagesdocker.Suivi
	// Messagerie : serveurs mailcow et Stalwart (SPEC § 375 et 379) ; Rapports
	// DMARC et TLS (§ 381). Peuvent être nil.
	Messagerie *messagerie.Parc
	Rapports   *rapportsmail.Suivi
	Pangolin   *pangolin.Suivi // tunnels (SPEC § 411) ; peut être nil
	Crowdsec   *crowdsec.Suivi // SPEC § 504 ; peut être nil
	// Trafic : bande passante par adresse (résumés NetFlow, demande du
	// 30/11) ; nil : onglet « Par adresse » vide.
	Trafic *trafic.Magasin
	// Habitudes : « d'habitude à cette heure-ci » (zone grise des courbes,
	// SPEC § 190) ; nil : pas de zone.
	Habitudes Habitudes
	// Niveau : niveau du journal du serveur (mode debug temporaire) ; peut être nil.
	Niveau *slog.LevelVar
	// Maintenant : horloge (remplaçable dans les tests).
	Maintenant func() time.Time
	// MajDemande, MajEtat : dossiers d'échange avec mirador-maj-serveur
	// (SPEC § 102) ; vides : mise à jour du serveur depuis l'interface
	// désactivée.
	MajDemande, MajEtat string
	// DossierAgent : binaires embarqués (MSI de l'agent Windows, SPEC
	// § 170) ; vide : celui de l'image.
	DossierAgent string
	// TLSInterne : le HTTPS est fait par mirador (MIRADOR_TLS_AUTO ou
	// MIRADOR_TLS_CERTIFICAT) ; TLS12Fichier : MIRADOR_TLS_12=oui dans
	// server.conf. Servent à la case « Accepter TLS 1.2 » (SPEC § 171).
	TLSInterne, TLS12Fichier bool
}

// TLS12Reglage : la case « Accepter TLS 1.2 » de la page Sécurité, lue
// par les écoutes HTTPS à chaque connexion (réglage en mémoire, relu à
// chaque enregistrement et chaque minute).
func (c *Console) TLS12Reglage() bool {
	s := c.securite.Load()
	return s != nil && s.TLS12
}

// Console : l'interface en marche.
type Console struct {
	verrouCyber sync.Mutex // « C'est voulu » : un clic à la fois
	// verrouBlocage : réglage de la liste de blocage, un clic à la fois.
	verrouBlocage sync.Mutex
	defis         defisConnexion // défis des connexions par passkey seule
	opt           Options
	db            *sql.DB
	journal       *slog.Logger
	sessions      *auth.Magasin
	verrous       *auth.Verrous
	securite      atomic.Pointer[Securite]
	mux           *http.ServeMux
	pages         *gabarits // français, prêts au démarrage
	// pagesEN : gabarits anglais, préparés au premier besoin (SPEC § 159).
	pagesEN        *gabarits
	pagesENUneFois sync.Once
	courbes        courbesGardees // SPEC § 523

	// prevenir : envoi d'un message de sécurité par les canaux de
	// notification (nil sans canaux ; remplaçable dans les tests).
	prevenir func(ctx context.Context, groupe, texte string)
	// informer : message d'information (résumé de la semaine, 27/11).
	informer func(ctx context.Context, groupe, texte string) bool
	messages antiRafale
	// dernierAuto : dernier passage de l'application automatique des modèles.
	dernierAuto  time.Time
	machinesAuto int // machines vues au dernier passage (rythme, SPEC § 141)
	// dernierVagues : dernier passage du déploiement par vagues.
	dernierVagues time.Time
	// dernierNettoyageConfiance : appareils de confiance expirés, une fois par heure.
	dernierNettoyageConfiance time.Time
	// pings : limite des appels /ping/<jeton> par adresse (SPEC § 80).
	pings limitePing
	// hooks : limite des messages des webhooks entrants, par adresse et par
	// webhook (SPEC § 256) ; hooksAudit : refus notés dans l'audit.
	hooks      limitePing
	hooksAudit auditRefus
	domotique  cacheDomotique // état lu par la domotique (SPEC § 555)
	// muMail : réglage des serveurs de messagerie ; placesMail : envois de
	// Stalwart lus en même temps (SPEC § 379).
	muMail     sync.Mutex
	muPangolin sync.Mutex // réglage des serveurs Pangolin (SPEC § 411)
	muCrowdsec sync.Mutex // réglage de CrowdSec (SPEC § 504)
	placesMail placesMail
	// hooksOuvertures : alertes ouvertes par webhook (SPEC § 303).
	hooksOuvertures *ingestion.Limiteur
	// integ : dernier calcul de fond des intégrations (SPEC § 256).
	integ cacheIntegrations
	// Liste de blocage (27/11) : lectures limitées, liste gardée 10 min.
	lecturesBlocage limitePing
	lecteursBlocage lecteursBlocage // qui lit la liste (SPEC § 323)
	suiviHetrix     suiviHetrix     // sondes HetrixTools (SPEC § 329)
	blocage         cacheBlocage
	adressesMirador adressesMirador // jamais bloquées (SPEC § 625)
	// statuts : limite des lectures de la page de statut publique (SPEC § 84).
	statuts limitePing

	// derniere : dernière version du serveur publiée (SPEC § 102).
	derniere cacheDerniere
	// dernierMajNuit : dernier passage de la mise à jour de nuit (10 min).
	dernierMajNuit time.Time

	muPremier    sync.Mutex
	echecs       echecsConsole // connexions ratées (SPEC § 350)
	cyberMenu    compteurCyber
	fondDirect   fondAttaques // couleurs du grand écran (SPEC § 510)
	pointsCyber  suiviPoints  // âge des points (SPEC § 396)
	sauvCyber    cacheSauvCyber
	jetonPremier string // jeton de création du premier admin ('' = plus de besoin)

	muComptes sync.Mutex
	comptes   map[int64]compteCache

	lecteur    *alertes.Lecteur // requêtes PromQL des pages (nil sans métriques)
	recherches chan struct{}    // recherches de logs en cours (3 au plus)
	// Places par compte (SPEC § 305), gardées jusqu'à la fin de l'envoi.
	placesPages *placesCompte // pages de logs : 4 par compte
	// Recherches de logs, puis flux en direct : logs, flux bloqués, machines.
	placesRecherche, placesFluxLogs, placesFluxDirect, placesDirect *placesCompte
	// placesVivant, nbVivant : onglets prévenus des changements (vivant.go).
	placesVivant   *placesCompte
	nbVivant       atomic.Int64
	placesExport   *placesCompte // export des logs : 1 par compte
	placesMasquage *placesCompte // essai du masquage : 1 par compte
	exports        chan struct{} // exports de logs en cours, tous comptes (3 au plus)
	oidc           etatOIDC      // connexion unique (SPEC § 177)

	conservationAppliquee Conservation // dernier réglage donné aux moteurs de stockage
	interfaceCourante     atomic.Pointer[ReglagesInterface]
	modulesCourant        atomic.Pointer[map[string]bool]   // modules masqués (SPEC § 167)
	ipamCourant           atomic.Int32                      // adresses IP : 0 pas encore lu, 1 désactivé, 2 activé (SPEC § 158)
	tableaux              atomic.Pointer[etatTableaux]      // tableaux en service (fournis + base)
	sante                 cacheSante                        // pastille « Santé de mirador » (dernier calcul)
	cacheMet              cacheMetriques                    // métriques reçues (assistant de requête)
	cacheValider          cacheAValider                     // éléments « à valider » par machine (menu, liste)
	verrousLevesLe        atomic.Int64                      // dernière levée des verrous vue (commande de secours)
	energieVue            atomic.Bool                       // une consommation mesurée (SPEC § 433)
	energieLe             atomic.Int64                      // dernière recherche, s
	basesVues             atomic.Bool                       // au moins une base de données suivie (SPEC § 406)
	basesLe               atomic.Int64                      // dernière recherche, s
	nomsAnciens           atomic.Pointer[map[string]string] // ancien nom → nom actuel (historique des machines renommées)
	retirees              cacheRetirees                     // machines supprimées encore dans les métriques (SPEC § 160)

	importMaj    etatImport          // import d'une version depuis GitHub (en arrière-plan)
	sourceGitHub flotte.SourceGitHub // adresse de GitHub (remplaçable dans les tests)
	versionsGH   cacheVersionsGitHub // 5 dernières versions du dépôt (SPEC § 37)

	muEtincelles     sync.Mutex
	etincellesCache  map[string]string
	etincellesExpire time.Time
	// Petites courbes du processeur des conteneurs (24 h, SPEC § 123).
	muEtincellesCt     sync.Mutex
	etincellesCtCache  map[string]string
	etincellesCtExpire time.Time
	quisAudit          valeursVues // choix « Par qui » du journal d'audit (SPEC § 625)
	canauxEnvois       valeursVues // choix « Canal » des envois
	classementsTW      cacheClassementsTW
	courbesTardives    courbesTardives
	cache              cacheRequetes
	annot              cacheAnnotations // alertes et événements des courbes d'une machine (SPEC § 31)
	derriere           derriere         // calculs refaits sans faire attendre (SPEC § 618)
	prevDisques        cachePrevisions  // « plein dans X j » des disques (SPEC § 31)
	rapportParcMois    string           // mois dont le rapport précédent est figé (SPEC § 495)
	rapportParcEssai   time.Time        // pas de nouvel essai avant
	tailleVM           cacheTailleVM    // usage des VM sur 30 jours (SPEC § 492)
	resumesTab         cacheResumes     // cartes de la liste des tableaux (maquette du 26/11)
	attenteResumes     time.Duration    // attente de leurs chiffres à l'ouverture (SPEC § 331)
	chaleur            cacheChaleur     // carte de chaleur du parc sur 24 h (SPEC § 31)
	cacheBP            cacheBP          // page « Bande passante » (60 s par période)
	cacheTW            cacheTW          // page « Trafic web » (60 s par période et filtres)
	heuresBP           heuresBP         // Bande passante : volumes précalculés par heure (7 j)
	lecteurBP          *alertes.Lecteur // lecteur du précalcul (ses propres places)
}

type compteCache struct {
	u      auth.Utilisateur
	expire time.Time
}

// dureeCacheCompte : un compte désactivé ou une 2FA réinitialisée par une
// commande (autre processus) prend effet en 10 s au plus.
const dureeCacheCompte = 10 * time.Second

// Nouvelle prépare l'interface. Si aucun compte n'existe, un jeton de
// création du premier admin est écrit dans le journal du serveur.
func Nouvelle(ctx context.Context, opt Options) (*Console, error) {
	if opt.Maintenant == nil {
		opt.Maintenant = heuresure.Maintenant
	}
	c := &Console{opt: opt, db: opt.DB, journal: opt.Journal, sessions: auth.NouveauMagasin(), verrous: auth.NouveauxVerrous(),
		comptes: map[int64]compteCache{}, cache: cacheRequetes{tout: map[string]entreeRequete{}},
		recherches: make(chan struct{}, 3),
		// Un compte ne prend jamais toutes les places communes (SPEC § 317).
		placesRecherche:  nouvellesPlaces(2),
		placesFluxLogs:   nouvellesPlaces(maxFluxLogs / 2),
		placesFluxDirect: nouvellesPlaces(maxFluxDirect / 2),
		placesVivant:     nouvellesPlaces(maxFluxVivant / 4),
		placesDirect:     nouvellesPlaces(direct.MaxAbonnes / 2),
		placesPages:      nouvellesPlaces(4),
		placesExport:     nouvellesPlaces(1),
		placesMasquage:   nouvellesPlaces(1),
		exports:          make(chan struct{}, 3),
		attenteResumes:   attenteResumesDefaut,
		hooksOuvertures:  ingestion.NouveauLimiteur(entrants.OuverturesHeure/3600.0, entrants.OuverturesReserve, 10_000)}
	if opt.Postier != nil {
		c.prevenir = opt.Postier.Prevenir
		c.informer = opt.Postier.Informer
	}
	if opt.Metriques != nil {
		// La base brute ou agrégée est choisie selon la période demandée.
		// Historique des machines renommées rattaché au nouveau nom (lecture).
		donnees := avecNomsAnciens(storage.QueryableFunc(func(mint, maxt int64) (storage.Querier, error) {
			q, _, err := opt.Metriques.Interroger(mint, maxt)
			return q, err
		}), c.anciensNoms, c.machinesRetirees)
		c.lecteur = alertes.NouveauLecteur(donnees, opt.Journal)
		// Précalcul de la page Bande passante : mêmes données, ses propres
		// places (le remplissage ne retarde pas les pages).
		c.lecteurBP = alertes.NouveauLecteur(donnees, opt.Journal)
	}
	c.lireNomsAnciens(ctx)
	if err := c.verrous.RelireAdresses(ctx, opt.DB, opt.Maintenant()); err != nil {
		c.journal.Warn("console : adresses connues non relues", "erreur", err)
	}
	s, err := LireSecurite(ctx, opt.DB)
	if err != nil {
		// Réglage abîmé : on reste sur les défauts (plus stricts) et on le dit.
		c.journal.Error("console : réglages de sécurité illisibles, valeurs par défaut", "erreur", err)
	}
	c.securite.Store(&s)
	if c.pages, err = gabaritsDe(i18n.FR); err != nil {
		return nil, err
	}
	c.appliquerConservation(ctx, c.maintenant())
	c.appliquerInterface(ctx, c.maintenant())
	c.appliquerModules(ctx)
	c.chargerPareFeu(ctx) // réglage « Pare-feu » de chaque machine (SPEC § 136)
	c.chargerTableaux(ctx)
	// Une levée de verrous ancienne ne compte pas (rien à lever au démarrage).
	var leve string
	if c.db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleVerrousLeves).Scan(&leve) == nil {
		n, _ := strconv.ParseInt(leve, 10, 64)
		c.verrousLevesLe.Store(n)
	}
	if err := c.preparerPremierAdmin(ctx); err != nil {
		return nil, err
	}
	c.mux = http.NewServeMux()
	// Modèles personnels (SPEC § 24.11) : relus ici aussi (le serveur les
	// charge au démarrage ; un modèle abîmé est signalé, les autres servent).
	if err := modeles.ChargerPerso(ctx, c.db); err != nil && c.journal != nil {
		c.journal.Warn("modèles personnels", "erreur", err)
	}
	c.routes()
	return c, nil
}

// maintenant : horloge de la console ; sans horloge (console construite à
// la main dans un test), l'heure réelle.
func (c *Console) maintenant() time.Time {
	if c.opt.Maintenant == nil {
		return time.Now()
	}
	return c.opt.Maintenant()
}

// preparerPremierAdmin : aucun compte par défaut (brief). Tant qu'aucun
// compte n'existe, un jeton aléatoire, valable jusqu'au prochain démarrage,
// est affiché dans le journal (docker logs mirador-server).
func (c *Console) preparerPremierAdmin(ctx context.Context) error {
	n, err := auth.NombreUtilisateurs(ctx, c.db)
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	c.jetonPremier = "mirador_premier_" + auth.Aleatoire(24)
	c.journal.Warn("console : aucun compte ; ouvrir /first-admin avec ce jeton à usage unique (valable jusqu'au prochain redémarrage)",
		"jeton", c.jetonPremier)
	return nil
}

// GeoIPActive : téléchargement automatique de la base GéoIP (réglage
// « Interface », activé par défaut).
func (c *Console) GeoIPActive() bool { return lireInterface(context.Background(), c.db).GeoIP }

// CertificatsActifs et ImagesActives : réglages décochés par défaut (SPEC §
// 395 et 400).
func (c *Console) CertificatsActifs() bool {
	return lireInterface(context.Background(), c.db).Certificats
}

// ImagesActives : voir CertificatsActifs.
func (c *Console) ImagesActives() bool {
	return lireInterface(context.Background(), c.db).ImagesDocker
}

// MalveillantsActif : listes publiques d'adresses (désactivé par défaut).
func (c *Console) MalveillantsActif() bool {
	return lireInterface(context.Background(), c.db).Malveillants
}

// CVEActive : réglage « Failles corrigées par les mises à jour ».
func (c *Console) CVEActive() bool { return lireInterface(context.Background(), c.db).CVE }

// Boucle : nettoyage des sessions, annulation des changements non confirmés,
// relecture des réglages de sécurité (changés par une commande).
func (c *Console) Boucle(ctx context.Context) {
	tic := time.NewTicker(5 * time.Second)
	defer tic.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tic.C:
			c.Tour(ctx)
		}
	}
}

// Tour : un passage de la boucle.
func (c *Console) Tour(ctx context.Context) {
	t := c.maintenant()
	if n, err := AnnulerExpires(ctx, c.db, t); err != nil {
		c.journal.Error("console : annulation des changements non confirmés", "erreur", err)
	} else if n > 0 {
		c.journal.Warn("console : changement non confirmé annulé (ancienne valeur remise)", "nombre", n)
		c.oublierComptes()
	}
	if s, err := LireSecurite(ctx, c.db); err == nil {
		c.securite.Store(&s)
	}
	c.leverSiDemande(ctx)
	// Modèles détectés appliqués automatiquement (réglage), une fois par
	// minute ; grand parc (SPEC § 141) : 1 min de plus par 250 machines
	// (~4 requêtes par machine à chaque passage).
	if t.Sub(c.dernierAuto) >= time.Minute*time.Duration(1+c.machinesAuto/250) {
		c.dernierAuto = t
		c.appliquerAuto(ctx, t)
	}
	// Déploiement par vagues (SPEC § 141) : avancé une fois par minute.
	if t.Sub(c.dernierVagues) >= time.Minute {
		c.dernierVagues = t
		if msg, err := flotte.AvancerDeploiement(ctx, c.db, t); err != nil {
			c.journal.Error("déploiement par vagues", "erreur", err)
		} else if msg != "" {
			c.journal.Info(msg)
		}
	}
	c.lireNomsAnciens(ctx)
	c.tourSante(ctx, t)        // pastille « Santé de mirador » (toutes les 2 min)
	c.tourIntegrations(ctx, t) // série mirador_integration_etat (toutes les 2 min, SPEC § 256)
	c.majNuit(ctx, t)
	c.tourEchecs(ctx, t)      // connexions ratées, par adresse (SPEC § 350)
	c.tourPointsCyber(ctx, t) // âge des points de cybersécurité (SPEC § 396)
	c.noterEnergie(ctx, t)    // entrée « Consommation électrique » (SPEC § 433)
	c.noterBases(ctx, t)      // entrée « Bases de données » du menu (SPEC § 406)
	c.tourResume(ctx, t)      // résumé de la semaine (27/11)
	c.tourRapportSauv(ctx, t) // rapport des sauvegardes (SPEC § 236.10)
	c.tourRapportParc(ctx, t) // rapport du mois fini (SPEC § 495)
	c.appliquerConservation(ctx, t)
	c.appliquerInterface(ctx, t)
	c.appliquerModules(ctx)
	s := c.securite.Load()
	// Sessions expirées, chacune avec ses durées (appareil de confiance :
	// les siennes). Avant (revue du 28/11) : durées ordinaires pour toutes ;
	// après 12 h, la session de confiance était retirée toutes les 5 s puis
	// recréée neuve depuis le disque (compteur de codes faux, mode
	// administration et défi passkey perdus).
	c.sessions.Nettoyer(func(x *auth.Session) bool { return c.expiree(x, t) })
	if in, max := s.DureesConfiance(); t.Sub(c.dernierNettoyageConfiance) >= time.Hour {
		c.dernierNettoyageConfiance = t
		if err := auth.NettoyerConfiance(ctx, c.db, t, in, max); err != nil {
			c.journal.Warn("appareils de confiance expirés non retirés", "erreur", err)
		}
	}
}

// lireNomsAnciens : table « ancien nom → nom actuel » (machines renommées),
// relue à chaque tour (5 s) et après un renommage.
func (c *Console) lireNomsAnciens(ctx context.Context) {
	if m, err := flotte.NomsAnciens(ctx, c.db); err == nil {
		c.nomsAnciens.Store(&m)
	}
}

// suivreNoms : machine renommée ou supprimée ; ce que la mémoire range par
// nom est relu tout de suite (réglage de lecture du pare-feu, compteur de
// la page Cybersécurité, alertes sur les logs).
func (c *Console) suivreNoms(ctx context.Context) {
	c.lireNomsAnciens(ctx)
	if err := c.ChargerAlertesLogs(ctx, 0); err != nil {
		c.journal.Warn("alertes sur les logs", "erreur", err)
	}
	c.chargerPareFeu(ctx)
	c.oublierCompteurCyber()
}

// anciensNoms : table en service (jamais nil).
func (c *Console) anciensNoms() map[string]string {
	if m := c.nomsAnciens.Load(); m != nil {
		return *m
	}
	return nil
}

// ServeHTTP : point d'entrée de toutes les requêtes de l'interface.
func (c *Console) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Signal d'une tâche planifiée (SPEC § 80) : avant la liste d'adresses
	// autorisées (un NAS ou un script du réseau local n'y est pas
	// forcément) ; protégé par le jeton, ne permet qu'une chose.
	if strings.HasPrefix(r.URL.Path, "/ping/") {
		c.servirPing(w, r)
		return
	}
	// Webhooks entrants (SPEC § 256) : même principe que /ping/, appelés
	// par des outils hors du réseau (Uptime Kuma, HetrixTools…).
	if strings.HasPrefix(r.URL.Path, cheminHookMail) { // événements de Stalwart (SPEC § 379)
		c.servirHookMail(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/hook/") {
		c.servirHook(w, r)
		return
	}
	// Liste de blocage (demande du 27/11) : lue par OPNsense et les VPS,
	// protégée par le jeton ; le script d'installation est public.
	if strings.HasPrefix(r.URL.Path, "/blocklist/") {
		c.ServirBlocage(w, r)
		return
	}
	// Page de statut publique (SPEC § 84) : même principe, en lecture seule.
	if strings.HasPrefix(r.URL.Path, "/status/") || r.URL.Path == "/status.css" || r.URL.Path == "/status.js" {
		c.servirStatut(w, r)
		return
	}
	ip := web.AdresseClient(r)
	if !c.securite.Load().AdresseAutorisee(ip) {
		c.journal.Warn("console : adresse non autorisée", "ip", ip.String(), "chemin", r.URL.Path)
		http.Error(w, i18n.T(langueRequete(r), "adresse non autorisée"), http.StatusForbidden)
		return
	}
	if r.URL.Path == cheminEtatExterne { // domotique : jeton à part, lecture seule (SPEC § 555)
		c.servirEtatExterne(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/static/") {
		servirStatique(w, r)
		return
	}
	// Icônes demandées à la racine par les téléphones (raccourci de l'écran
	// d'accueil, retour du 23/11 : « on ne voit pas l'icône ») : publiques,
	// comme le reste de /static/ (avant : redirigées vers la connexion).
	if vers, ok := iconesRacine[r.URL.Path]; ok {
		r2 := r.Clone(r.Context())
		r2.URL.Path = vers
		servirStatique(w, r2)
		return
	}
	if r.URL.Path == "/sw.js" { // service worker des notifications (SPEC § 35)
		servirSW(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && !memeOrigine(r) {
		c.journal.Warn("console : requête d'un autre site refusée", "ip", ip.String(), "chemin", r.URL.Path,
			"origine", r.Header.Get("Origin"))
		http.Error(w, i18n.T(langueRequete(r), "requête refusée (origine)"), http.StatusForbidden)
		return
	}
	// Pages, fragments et réponses JSON compressés si le navigateur
	// l'accepte (SPEC § 182, revue de l'interface du 10/12) ; jamais les
	// flux en direct (voir compression.go).
	g := avecCompression(w, r)
	defer g.fin()
	c.mux.ServeHTTP(g, r)
}

// memeOrigine : refuse une écriture lancée depuis un autre site (CSRF), en
// plus du cookie SameSite=Strict et du jeton CSRF de la session.
// Sec-Fetch-Site (envoyé par tous les navigateurs récents) fait foi ; sinon
// l'en-tête Origin doit désigner ce serveur (nginx doit transmettre Host).
func memeOrigine(r *http.Request) bool {
	if s := r.Header.Get("Sec-Fetch-Site"); s != "" {
		return s == "same-origin" || s == "none"
	}
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		return err == nil && u.Host == r.Host
	}
	return true
}

// --- Requête authentifiée ----------------------------------------------------------

// req : une requête avec sa session et son compte.
type req struct {
	w  http.ResponseWriter
	r  *http.Request
	s  *auth.Session // copie
	u  auth.Utilisateur
	ip netip.Addr
	t  time.Time
	l  i18n.Langue // langue de l'interface (SPEC § 159)
	// debut : heure réelle d'arrivée de la requête (en-tête Server-Timing
	// des pages, SPEC § 221) ; t peut être une horloge simulée en essai.
	debut time.Time
}

// qui : nom noté dans l'audit.
func (q *req) qui() string { return "web:" + q.u.Nom }

func (q *req) admin() bool { return q.u.Role == auth.RoleAdmin }

// sansParametres : la même demande sans « ?… », pour calculer le contenu
// d'une autre page : ses filtres ne sont pas ceux de la page ouverte.
func (q *req) sansParametres() *req {
	autre := *q
	autre.r = q.r.WithContext(q.r.Context())
	autre.r.URL = &url.URL{Path: q.r.URL.Path}
	return &autre
}

type gestionnaire func(*req)

// lecture : page accessible à tout compte connecté.
func (c *Console) lecture(f gestionnaire) http.HandlerFunc {
	return c.protegerP(auth.RoleLecture, false, f)
}

// sessionPermise : le compte permet-il encore cette session ? Règle unique
// des pages (protegerP) et des flux en direct (fluxValable) : avant, les
// flux exigeaient toujours une 2FA et coupaient au bout de 10 s la session
// de connexion unique d'un compte lecture sans 2FA, que les pages acceptent
// (revue du 17/12).
func sessionPermise(s *auth.Session, u auth.Utilisateur) bool {
	// Session ouverte par la connexion unique sans la 2FA de mirador
	// (SPEC § 177) : seulement pour un compte lecture encore lié (lien
	// retiré ou compte passé admin = session fermée), que le compte ait
	// une 2FA ou non. Revue du 10/12 (SPEC § 181) : avant, un compte
	// promu admin qui avait une 2FA gardait cette session, sans avoir
	// donné de code.
	oidcRefuse := s.ParOIDC && (u.SujetOIDC == "" || u.Role != auth.RoleLecture)
	// Sans 2FA créée : seulement une telle session de connexion unique.
	sansDeuxFA := u.TOTP == "" && !s.ParOIDC
	return !u.Desactive && u.Generation == s.Generation && !sansDeuxFA && !oidcRefuse
}

// limite : page de lecture ouverte aussi aux comptes limités à un site ou à
// un groupe (SPEC § 176). Elle ne doit lire les machines, métriques, logs et
// alertes que par les points de passage filtrés (voir perimetre.go).
func (c *Console) limite(f gestionnaire) http.HandlerFunc {
	return c.protegerP(auth.RoleLecture, true, f)
}

// admin : action réservée au rôle admin.
func (c *Console) admin(f gestionnaire) http.HandlerFunc { return c.proteger(auth.RoleAdmin, f) }

func (c *Console) proteger(role string, f gestionnaire) http.HandlerFunc {
	return c.protegerP(role, false, f)
}

// protegerP : ouvertLimite = page permise à un compte limité (SPEC § 176).
func (c *Console) protegerP(role string, ouvertLimite bool, f gestionnaire) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t := c.maintenant()
		q := &req{w: w, r: r, ip: web.AdresseClient(r), t: t, debut: time.Now()}
		ck, _ := r.Cookie(auth.NomCookie)
		if ck != nil {
			q.s = c.sessions.Lire(ck.Value)
			// Appareil de confiance (SPEC § 78) : session reprise depuis le
			// disque (PWA rouverte, serveur redémarré).
			if q.s == nil {
				q.s = c.restaurerConfiance(r.Context(), ck.Value, q.ip.String(), t)
			}
		}
		if q.s != nil && c.expiree(q.s, t) {
			if q.s.Confiance {
				_ = auth.OublierConfiance(r.Context(), c.db, q.s.Empreinte)
			}
			c.sessions.Supprimer(q.s.Empreinte)
			q.s = nil
		}
		if q.s == nil {
			c.versConnexion(w, r)
			return
		}
		if q.s.Etape != auth.EtapeComplet {
			http.Redirect(w, r, cheminEtape(q.s.Etape), http.StatusSeeOther)
			return
		}
		u, err := c.compte(r.Context(), q.s.UtilisateurID, t)
		if err != nil || !sessionPermise(q.s, u) {
			c.sessions.Supprimer(q.s.Empreinte)
			c.versConnexion(w, r)
			return
		}
		q.u = u
		q.l = langueCompte(u, r)
		r = r.WithContext(alertes.PourCompte(r.Context(), u.ID)) // places de lecture par compte (SPEC § 317)
		q.r = r
		// Rôle AVANT le jeton CSRF : lire le jeton d'un formulaire lit tout
		// le corps de la requête (jusqu'à 31 Mio pour la publication d'une
		// version). Un compte lecture est refusé sans que rien ne soit lu
		// (audit du 16/11, SPEC § 34).
		if role == auth.RoleAdmin && u.Role != auth.RoleAdmin {
			c.refuser(q, "réservé aux administrateurs")
			return
		}
		// Compte limité à un site ou à un groupe (SPEC § 176) : seulement les
		// pages prévues pour lui, et son périmètre suit la requête.
		if p := auth.PerimetreDe(u); p.Limite() {
			if !ouvertLimite {
				if r.Method == http.MethodGet && r.URL.Path == "/" {
					http.Redirect(w, r, "/machines", http.StatusSeeOther)
					return
				}
				c.refuser(q, "page non disponible pour un compte limité à un site ou à un groupe")
				return
			}
			pr, err := c.perimetreDuCompte(r.Context(), p)
			if err != nil {
				http.Error(w, q.T("erreur interne"), http.StatusInternalServerError)
				return
			}
			r = r.WithContext(avecPerimetre(r.Context(), pr))
			q.r = r
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			jeton := r.Header.Get("X-CSRF")
			if jeton == "" {
				jeton = r.PostFormValue("csrf")
			}
			if subtle.ConstantTimeCompare([]byte(jeton), []byte(q.s.CSRF)) != 1 {
				c.journal.Warn("console : jeton CSRF absent ou faux", "ip", q.ip.String(), "utilisateur", u.Nom, "chemin", r.URL.Path)
				// Formulaire (pas un appel de script) : rien n'est fait, la
				// page est rechargée avec un message (avant : page d'erreur
				// brute, retour du 21/11).
				// Seulement un jeton présent mais périmé (page restée ouverte) :
				// sans jeton du tout, refus net.
				if jeton != "" && r.Header.Get("X-CSRF") == "" && r.Header.Get("X-Requested-With") == "" {
					c.flash(q, "", "la page avait expiré : elle a été rechargée, rien n'a été fait ; recommencer")
					http.Redirect(w, r, pageDOrigine(r), http.StatusSeeOther) // #nosec G710 -- pageDOrigine : chemin du même site seulement, sinon « / »
					return
				}
				http.Error(w, q.T("jeton de formulaire invalide : recharger la page"), http.StatusForbidden)
				return
			}
		}
		// Requête de fond (compteurs du menu, SPEC § 221 ; liste des mails,
		// § 412) : pas une activité, la session expire toujours après
		// l'inactivité réglée.
		if r.URL.Path != cheminCompteursMenu && r.URL.Path != cheminListeMail && !deFond(r) {
			c.sessions.Modifier(q.s.Empreinte, func(s *auth.Session) { s.Vue = t })
			c.toucherConfiance(r.Context(), q.s, t)
		}
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			q.r = r.WithContext(avecMemoMachines(r.Context()))
		}
		f(q)
		c.annoncerAction(r)
	}
}

// pageDOrigine : page d'où vient le formulaire (en-tête Referer, même site
// seulement), sinon l'accueil. Jamais une adresse d'un autre site.
func pageDOrigine(r *http.Request) string {
	u, err := url.Parse(r.Referer())
	if err != nil || u.Host != r.Host || !strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") || strings.ContainsAny(u.Path, "\\\r\n") {
		return "/"
	}
	// Chemin et paramètres seulement : jamais d'hôte ni de schéma.
	v := u.EscapedPath()
	if u.RawQuery != "" {
		v += "?" + u.RawQuery
	}
	return v
}

// versConnexion : page de connexion pour une page, 401 pour un appel de
// script (fetch) ou une écriture.
//
// Deux aides pour les liens reçus ailleurs (notification Telegram, e-mail,
// favori), SPEC § 34.5 :
//   - la page demandée est gardée (« suite ») : on y arrive après la
//     connexion, au lieu de l'accueil ;
//   - lien ouvert depuis un autre site : le navigateur n'envoie pas le
//     cookie de session (SameSite=Strict), même si l'on est connecté. Une
//     page relais recharge alors la même adresse « de l'intérieur » : cette
//     fois le cookie part, et la page s'affiche sans se reconnecter. Le
//     cookie reste Strict, et le relais ne sert que pour afficher une page
//     (GET) : une écriture venue d'un autre site est toujours refusée.
func (c *Console) versConnexion(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && r.Header.Get("X-Requested-With") == "" {
		suite := suiteLocale(r.URL.RequestURI())
		if _, err := r.Cookie(auth.NomCookie); err != nil && suite != "" && lienExterne(r) {
			c.gab(langueRequete(r)).relais(w, suite)
			return
		}
		vers := "/login"
		if suite != "" {
			vers += "?suite=" + url.QueryEscape(suite)
		}
		http.Redirect(w, r, vers, http.StatusSeeOther)
		return
	}
	// Formulaire envoyé depuis une page (SPEC § 571) : rien n'est fait, on se
	// connecte, puis la même page revient avec la saisie remise.
	if pageVoulue(r) {
		poserCookieReprise(w, "1", dureeReprise)
		vers := "/login"
		if suite := suiteLocale(pageDOrigine(r)); suite != "" {
			vers += "?suite=" + url.QueryEscape(suite)
		}
		http.Redirect(w, r, vers, http.StatusSeeOther)
		return
	}
	http.Error(w, i18n.T(langueRequete(r), "session expirée : se reconnecter"), http.StatusUnauthorized)
}

// lienExterne : page ouverte en cliquant un lien depuis un autre site ou
// une autre application (en-têtes Sec-Fetch-* des navigateurs récents).
func lienExterne(r *http.Request) bool {
	s := r.Header.Get("Sec-Fetch-Site")
	return (s == "cross-site" || s == "same-site") && r.Header.Get("Sec-Fetch-Mode") == "navigate" &&
		r.Header.Get("Sec-Fetch-Dest") == "document"
}

// suiteLocale : page de ce site où revenir après la connexion ("" : aucune,
// on ira à l'accueil). Jamais une adresse d'un autre site, ni les pages de
// connexion, ni les adresses appelées par les scripts.
func suiteLocale(v string) string {
	if v == "" || len(v) > 512 {
		return ""
	}
	s := retourLocal(v)
	if s == "/" {
		return ""
	}
	for _, p := range []string{"/login", "/logout", "/first-admin", "/static/", "/fragments/", "/data/", "/sante", cheminVivant} {
		if strings.HasPrefix(s, p) {
			return ""
		}
	}
	return s
}

func cheminEtape(e string) string {
	if e == auth.EtapeCreer {
		return "/login/2fa-setup"
	}
	return "/login/code"
}

// compte : compte lu en base, gardé 10 s en mémoire.
func (c *Console) compte(ctx context.Context, id int64, t time.Time) (auth.Utilisateur, error) {
	c.muComptes.Lock()
	cc, ok := c.comptes[id]
	c.muComptes.Unlock()
	if ok && t.Before(cc.expire) {
		return cc.u, nil
	}
	u, err := auth.LireUtilisateurID(ctx, c.db, id)
	if err != nil {
		return u, err
	}
	c.muComptes.Lock()
	if len(c.comptes) > 1000 {
		c.comptes = map[int64]compteCache{}
	}
	c.comptes[id] = compteCache{u: u, expire: t.Add(dureeCacheCompte)}
	c.muComptes.Unlock()
	return u, nil
}

// oublierComptes : après une modification faite ici, relire tout de suite.
func (c *Console) oublierComptes() {
	c.muComptes.Lock()
	c.comptes = map[int64]compteCache{}
	c.muComptes.Unlock()
}

// flash : message affiché une fois sur la page suivante.
func (c *Console) flash(q *req, ok, erreur string) {
	// Messages écrits par le serveur : traduits (SPEC § 159), puis
	// « 1 règle(s) » → « 1 règle ».
	// Le nom d'une machine en tête garde son écriture (SPEC § 570).
	var noms []string
	if ms, err := c.machines(q.r.Context()); err == nil {
		for _, m := range ms {
			noms = append(noms, m.Nom)
		}
	}
	ok, erreur = texteRetour(q, ok, noms...), texteRetour(q, erreur, noms...)
	c.sessions.Modifier(q.s.Empreinte, func(s *auth.Session) { s.Flash, s.Alerte = ok, erreur })
}

// texteRetour : message de retour traduit. Plusieurs erreurs réunies
// (errors.Join : une par ligne) sont traduites une à une. noms : machines
// dont le nom ne prend pas de majuscule en tête.
func texteRetour(q *req, s string, noms ...string) string {
	if s == "" {
		return s
	}
	lignes := strings.Split(s, "\n")
	for i, l := range lignes {
		lignes[i] = majusculeMessage(champEnClair(q.l, accorderTexteL(q.l, q.T(l))), noms)
	}
	return strings.Join(lignes, "\n")
}

// retour : après une écriture, message puis redirection (303 : le
// navigateur recharge en GET, pas de double envoi du formulaire).
func (c *Console) retour(q *req, vers string, err error, ok string) {
	if err != nil {
		c.flash(q, "", err.Error())
		// Retour du 22/11 : le message d'erreur est en haut de la page ; sans
		// l'ancre, la page s'ouvre là où on le voit (avec l'ancre, elle
		// sautait au formulaire et l'erreur passait inaperçue). Les grands
		// champs de texte sont réaffichés tels que saisis.
		if i := strings.IndexByte(vers, '#'); i >= 0 {
			vers = vers[:i]
		}
		c.garderSaisie(q)
	} else {
		c.flash(q, ok, "")
	}
	http.Redirect(q.w, q.r, vers, http.StatusSeeOther)
}

// champsGardes : grands champs de texte réaffichés après un refus (jamais
// un secret ni un code).
// Revue du 16/12 (SPEC § 230.3) : « exportateur_adresse » (relu par la page
// machine mais oublié ici) et le formulaire « Ajouter un sous-réseau » de
// l'IPAM (noms propres « reseau_* », pour ne pas se mêler aux autres
// formulaires).
var champsGardes = []string{"sondes", "emetteurs", "sonde_adresse", "sonde_nom", "emetteur_adresse", "exportateur_adresse", "dep_conteneurs",
	"reseau_prefixe", "reseau_nom", "reseau_vlan", "reseau_site",
	// Notes libres d'une machine (SPEC § 248.1) : jamais perdues sur un refus.
	"notes",
	// Carnet d'interventions (SPEC § 498).
	"carnet_le", "carnet_texte",
	// Échéances à la main et dossier de reprise (SPEC § 500 et 502).
	"ech_nom", "ech_date", "ech_note", "reprise_consignes",
	// « Jamais bloquées » (SPEC § 323) : une ligne fausse ne fait plus tout retaper.
	"exclus",
	// Vu d'Internet : adresses à tester et domaines à vérifier (revue du 25/12).
	"adresses", "domaines",
	// Note d'un domaine (SPEC § 470).
	"domaine_prix", "domaine_responsable", "domaine_note", "domaine_expire"}

// garderSaisie : texte des champs gardés, pour un seul affichage.
func (c *Console) garderSaisie(q *req) {
	saisie := map[string]string{}
	noms := champsGardes
	if q.r.URL.Path == "/settings/agents" { // SPEC § 568 : une valeur fausse ne fait plus tout retaper
		noms = nomsChampsAgent()
	}
	for _, nom := range noms {
		if v := q.r.PostFormValue(nom); v != "" && len(v) <= 20000 {
			saisie[nom] = v
		}
	}
	if len(saisie) > 0 {
		c.sessions.Modifier(q.s.Empreinte, func(s *auth.Session) { s.Saisie = saisie })
	}
}

// delaiEssaiPush : temps entre deux notifications d'essai d'une session.
const delaiEssaiPush = 10 * time.Second

// essaisSensiblesMax : codes 2FA (ou mots de passe) faux tolérés pendant
// une session complète ; au-delà, la session est fermée (un cookie volé ne
// permet pas d'essayer les codes sans fin, revue du 11/11).
const essaisSensiblesMax = 5

var (
	// errCodeDemande : action sensible lancée sans code 2FA, mode
	// administration fermé.
	errCodeDemande   = errors.New("action protégée : code 2FA demandé (ou ouvrir le mode administration dans « Mon compte »)")
	errTropEssais    = errors.New("trop d'essais : réessayer plus tard")
	errSessionFermee = errors.New("trop d'essais : session fermée, se reconnecter")
)

// sensibleBloque : adresse ou compte verrouillé (vérifié AVANT tout calcul).
func (c *Console) sensibleBloque(q *req) bool {
	return c.verrous.BloqueAdresse(q.ip.String(), q.t) || c.verrous.BloqueCompte(q.u.Nom, q.ip.String(), q.t)
}

// debuterSensible : essai réservé avant la vérification d'un code ou d'un
// mot de passe (rafale de requêtes simultanées : voir verrou.go).
func (c *Console) debuterSensible(q *req) (finir func(), ok bool) {
	return c.verrous.Debuter(q.u.Nom, q.ip.String(), c.securite.Load().Echecs, q.t)
}

// echecSensible : compté par adresse ET par compte, et dans la session ;
// au 5e, la session est fermée.
func (c *Console) echecSensible(q *req, raison string) error {
	c.echecConnexion(q.ip.String(), q.u.Nom, true, raison, q.t)
	n := 0
	c.sessions.Modifier(q.s.Empreinte, func(s *auth.Session) { s.EssaisSensibles++; n = s.EssaisSensibles })
	if n >= essaisSensiblesMax {
		// Appareil de confiance : oublié aussi, sinon la session revenait
		// aussitôt depuis le disque avec un compteur à zéro (relecture du
		// 21/11). Le disque d'abord, voir restaurerConfiance.
		_ = auth.OublierConfiance(q.r.Context(), c.db, q.s.Empreinte)
		c.sessions.Supprimer(q.s.Empreinte)
		c.journal.Warn("console : session fermée après trop d'essais", "ip", q.ip.String(), "utilisateur", q.u.Nom)
		return errSessionFermee
	}
	return nil
}

// DureeModeAdmin : durée par défaut du mode administration (réglable dans
// Réglages › Sécurité : 0 à 60 min).
const DureeModeAdmin = 10 * time.Minute

// dureeModeAdmin : durée réglée (0 = mode administration désactivé).
func (c *Console) dureeModeAdmin() time.Duration {
	if s := c.securite.Load(); s != nil {
		return time.Duration(s.ModeAdmin)
	}
	return DureeModeAdmin
}

// verifierCode : code 2FA d'une action sensible (brief). Mode administration
// (demande du 14/11) : sans code saisi, accepté tant que le mode est ouvert
// (10 min après le dernier code juste, comme le « sudo » de GitHub).
func (c *Console) verifierCode(q *req) error {
	if strings.TrimSpace(q.r.PostFormValue("code")) == "" {
		if q.admin() && q.t.Before(q.s.AdminJusqua) && c.dureeModeAdmin() > 0 {
			return nil
		}
		// Aucun code saisi et mode fermé : message clair, et ce n'est pas
		// un essai manqué (rien n'est compté).
		return errCodeDemande
	}
	if err := c.verifierCodeFrais(q); err != nil {
		return err
	}
	if d := c.dureeModeAdmin(); d > 0 && q.admin() {
		jusqua := q.t.Add(d)
		c.sessions.Modifier(q.s.Empreinte, func(s *auth.Session) { s.AdminJusqua = jusqua })
		q.s.AdminJusqua = jusqua
	}
	return nil
}

// verifierCodeFrais : nouvelle saisie du code 2FA, toujours (sécurité des
// comptes : mots de passe, 2FA, passkeys, utilisateurs). Un code ne sert
// qu'une fois.
func (c *Console) verifierCodeFrais(q *req) error {
	code := q.r.PostFormValue("code")
	if c.sensibleBloque(q) {
		return errTropEssais
	}
	finir, libre := c.debuterSensible(q)
	if !libre {
		return errTropEssais
	}
	defer finir()
	// Compte relu : la copie gardée 10 s peut dater d'avant une reprise en
	// main par une commande (SPEC § 310).
	if u, err := auth.LireUtilisateurID(q.r.Context(), c.db, q.u.ID); err != nil {
		return err
	} else if u.Desactive || u.Generation != q.s.Generation {
		return auth.ErrCompteChange
	}
	secret, err := c.dechiffrerTOTP(q.u.TOTP)
	if err != nil {
		return err
	}
	pas, ok := auth.VerifierTOTP(secret, code, q.t, q.u.TOTPDernier)
	if ok {
		ok, err = auth.NoterPasTOTP(q.r.Context(), c.db, q.u.ID, pas, q.t)
		if err != nil {
			return err
		}
	}
	c.oublierComptes()
	if !ok {
		if err := c.echecSensible(q, "code 2FA faux (action sensible)"); err != nil {
			return err
		}
		return errors.New("code 2FA faux ou déjà utilisé")
	}
	return nil
}

// postOuvrirModeAdmin : ouvre le mode administration avec un code 2FA, sans
// attendre une action sensible (page « Mon compte », et repli sans
// JavaScript des boutons protégés). Retour à la page d'où l'on vient.
func (c *Console) postOuvrirModeAdmin(q *req) {
	vers := retourLocal(q.r.PostFormValue("retour"))
	if c.dureeModeAdmin() <= 0 {
		c.retour(q, vers, errors.New("mode administration désactivé (Réglages › Sécurité) : le code est demandé à chaque action"), "")
		return
	}
	if err := c.verifierCodeFrais(q); err != nil {
		c.retour(q, vers, err, "")
		return
	}
	jusqua := q.t.Add(c.dureeModeAdmin())
	c.sessions.Modifier(q.s.Empreinte, func(s *auth.Session) { s.AdminJusqua = jusqua })
	c.retour(q, vers, nil, fmt.Sprintf("mode administration ouvert jusqu'à %s", heureCourte(jusqua.Unix(), q.t)))
}

// postQuitterModeAdmin : ferme le mode administration avant la fin des
// 10 minutes (le code 2FA est de nouveau demandé).
func (c *Console) postQuitterModeAdmin(q *req) {
	c.sessions.Modifier(q.s.Empreinte, func(s *auth.Session) { s.AdminJusqua = time.Time{} })
	c.retour(q, "/", nil, "mode administration fermé : le code 2FA est de nouveau demandé")
}

// iconesRacine : adresses d'icônes que les navigateurs et les téléphones
// demandent d'eux-mêmes, sans lire la page.
var iconesRacine = map[string]string{
	"/favicon.ico":                      "/static/icones/favicon.ico",
	"/apple-touch-icon.png":             "/static/icones/icone-apple-180.png",
	"/apple-touch-icon-precomposed.png": "/static/icones/icone-apple-180.png",
}

// lectureIncomplete : une lecture de la base coupée en route (requête
// annulée, base occupée…) donnait une liste incomplète sans rien dire
// (revue du 27/11) ; elle est au moins notée dans le journal du serveur.
func (c *Console) lectureIncomplete(err error, quoi string) {
	if err != nil && c.journal != nil {
		c.journal.Warn("console : lecture de la base incomplète", "partie", quoi, "erreur", err)
	}
}
