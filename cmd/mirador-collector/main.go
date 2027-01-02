// SPDX-License-Identifier: GPL-3.0-or-later

// mirador-collector : collecteur du LAN de mirador-stack (SPEC § 23.13).
//
// Il relève les équipements sans agent (Synology, UniFi, imprimante…) et
// envoie au serveur en HTTPS, comme mirador-agent. C'est le seul programme
// de mirador qui écoute (syslog, partie 4), et seulement sur une adresse
// privée du LAN. Il n'exécute aucun ordre reçu.
//
// Utilisation :
//
//	mirador-collector                  démarre (config /etc/mirador-collector/collector.conf)
//	mirador-collector -config FICHIER  autre fichier de configuration
//	mirador-collector -verifier        vérifie la configuration et le token, puis s'arrête
//	mirador-collector -diagnostic      teste la liaison avec le serveur et dit ce qui bloque
//	mirador-collector -self-test       contrôle à vide (mise à jour) ; code 0 si tout va bien
//	mirador-collector -retour-arriere  remet la version précédente (mise à jour ratée)
//	mirador-collector -version         affiche la version
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"sync/atomic"
	"syscall"
	"time"

	"mirador-stack/internal/agent"
	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/diagnostic"
	"mirador-stack/internal/agent/direct"
	"mirador-stack/internal/agent/distant"
	"mirador-stack/internal/agent/envoi"
	"mirador-stack/internal/agent/majagent"
	"mirador-stack/internal/agent/remotewrite"
	"mirador-stack/internal/collecteur"
	"mirador-stack/internal/collecteur/compagnon"
	"mirador-stack/internal/collecteur/dhcpvu"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/relance"
	"mirador-stack/internal/version"
)

func main() {
	code := lancer(os.Args[1:], os.Stdout, os.Stderr)
	if code == relance.Code {
		// Configuration modifiée : relance sur place (voir le paquet relance).
		err := relance.Executer()
		fmt.Fprintf(os.Stderr, "relance sur place impossible (%v) : systemd relance\n", err)
		code = 0
	}
	os.Exit(code)
}

func lancer(args []string, sortie, erreurs io.Writer) int {
	// Ce binaire est mirador-collector : manifestes, noms des binaires
	// installés et capacités annoncées au serveur.
	majagent.ProduitCourant = protocole.ProduitCollecteur
	// Direct (SPEC § 97) : sa page « Machine » montre ses relevés chaque
	// seconde, comme un agent (retour du 22/11 : « En ce moment n'est pas en
	// direct sur le collecteur »). Même boucle que l'agent (distant.Lien).
	// NetFlow (SPEC § 146) : clé « netflow » comprise ; l'interface ne la
	// règle qu'aux collecteurs qui l'annoncent (un plus ancien refuserait
	// toute sa configuration). Leazone et scan ping de l'IPAM (SPEC § 163) :
	// même règle pour les clés « leazone » et « ipam_ping ».
	// Voisins ARP / NDP (SPEC § 163) : clé « ipam_voisins » comprise.
	// Serveurs de secours du cluster Leazone (SPEC § 164) : champ
	// « leazone.secours » compris. Découverte des services (SPEC § 197) :
	// clé « decouverte » comprise. Cartes de gestion (SPEC § 199) : « bmc ».
	// SNMP v1/v2c, tous niveaux v3 et topologie (SPEC § 214.6) : « snmp2 ».
	// Préréglage SNMP « onduleur » (SPEC § 437) : « snmp-onduleur ».
	// Hôtes VMware par l'API vSphere (SPEC § 214.8) : « vsphere ».
	// Veeam et Commvault par leur API REST (SPEC § 257) : « sauvegardes_api »,
	// Synology compris (SPEC § 628) : « sauv-synology ».
	// Texte interdit des sondes HTTP (SPEC § 244) : « sondes-interdit ».
	distant.Capacites = protocole.CapaciteCollecteur + "," + protocole.CapaciteSondes + "," + protocole.CapaciteSonder + "," + protocole.CapaciteSondesInterdit + "," + protocole.CapaciteDirect +
		"," + config.CapaciteNetFlow + "," + config.CapaciteLeazone + "," + config.CapaciteIpamPing +
		"," + protocole.CapaciteIpamVoisins + "," + config.CapaciteLeazoneSecours + "," + protocole.CapaciteProxy +
		"," + config.CapaciteExporteurs + "," + config.CapaciteDecouverte + "," + config.CapaciteBmc + "," + config.CapaciteSNMP2 + "," + config.CapaciteVSphere + "," + config.CapaciteSauvegardesAPI +
		"," + config.CapaciteOnduleur + "," + config.CapaciteSynology

	fs := flag.NewFlagSet("mirador-collector", flag.ContinueOnError)
	fs.SetOutput(erreurs)
	chemin := fs.String("config", "/etc/mirador-collector/collector.conf", "fichier de configuration")
	verifier := fs.Bool("verifier", false, "vérifier la configuration et le token, puis s'arrêter")
	diag := fs.Bool("diagnostic", false, "tester la liaison avec le serveur (DNS, TLS, token, heure) et dire ce qui bloque")
	selfTest := fs.Bool("self-test", false, "contrôle à vide, sans envoi")
	retourArriere := fs.Bool("retour-arriere", false, "remettre la version précédente (mise à jour en échec)")
	dossierBin := fs.String("dossier-bin", "/var/lib/mirador-collector/bin", "dossier des binaires (mise à jour)")
	afficherVersion := fs.Bool("version", false, "afficher la version")
	modeProcessus := fs.Bool("processus", false, "compagnon sans réseau : relève les processus de la machine (service mirador-collector-processus)")
	modeDHCP := fs.Bool("dhcp", false, "chercher une fois les serveurs DHCP du réseau (service mirador-collector-dhcp)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *modeDHCP {
		return chercherDHCP(erreurs)
	}
	if *modeProcessus {
		return lancerCompagnon(erreurs)
	}
	if *afficherVersion {
		fmt.Fprintln(sortie, "mirador-collector", version.Complete())
		return 0
	}
	if *retourArriere {
		if err := majagent.NewInstallateur(*dossierBin, *chemin).RetourArriere("le nouveau collecteur ne démarre pas"); err != nil {
			fmt.Fprintf(erreurs, "retour arrière : %v\n", err)
			// Échec non noté (disque plein) : la version précédente est
			// quand même remise. Code 0, sinon systemd ne la relance pas.
			if !errors.Is(err, majagent.ErrEchecNonNote) {
				return 1
			}
		}
		fmt.Fprintln(sortie, "version précédente remise en service")
		return 0
	}
	// Plafond mémoire souple (objectif < 40 Mio, SPEC § 23.3).
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(35 << 20)
	}

	// Réglages par défaut du collecteur, avec son propre dossier de tampon
	// disque (revue du 29/11, A3).
	locale, err := config.LireFichierDepuis(*chemin, collecteur.ConfigDefaut())
	if err != nil {
		fmt.Fprintf(erreurs, "configuration %s invalide :\n%v\n", *chemin, err)
		return 1
	}
	// Autorité de certification interne (MIRADOR_CA, SPEC § 169), avant tout
	// échange avec le serveur.
	if locale.FichierCA != "" {
		if _, err := envoi.ChargerAutorites(locale.FichierCA); err != nil {
			fmt.Fprintf(erreurs, "MIRADOR_CA %s : %v\n", locale.FichierCA, err)
			return 1
		}
	}
	journal := slog.New(slog.NewTextHandler(erreurs, &slog.HandlerOptions{Level: niveau(locale.NiveauLog)}))
	cfg := distant.ConfigAuDemarrage(locale, journal)
	// Proxy sortant (MIRADOR_PROXY ou interface, SPEC § 174), avant tout
	// échange avec le serveur.
	distant.ReglerProxy(cfg.Proxy)

	if *diag {
		// Diagnostic de la liaison (SPEC § 194) : lancé à la main par
		// l'administrateur ; une seule requête, en lecture.
		return diagnostic.Ecrire(sortie, "mirador-collector", diagnostic.Lancer(context.Background(), optionsDiagnostic(cfg)))
	}
	if *selfTest {
		return controle(cfg, journal, sortie)
	}

	ctx, arreter := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer arreter()
	envoi.PartagerConnexion() // une seule connexion vers le serveur
	client := distant.NouveauClient()
	if distant.AEnroler(cfg) {
		if *verifier {
			fmt.Fprintln(sortie, "configuration valide ; enrôlement à faire au démarrage (jeton présent)")
			return 0
		}
		if err := distant.EnrolerAvecJeton(ctx, cfg, client, journal); err != nil {
			if errors.Is(err, context.Canceled) {
				return 0
			}
			journal.Error("enrôlement impossible", "erreur", err)
			return 1
		}
	}
	token, err := config.LireToken(cfg.FichierToken)
	if err != nil {
		fmt.Fprintf(erreurs, "token : %v\n", err)
		return 1
	}
	if *verifier {
		fmt.Fprintf(sortie, "configuration et token valides (collecteur %s, %d équipement(s))\n", cfg.Nom, len(cfg.Collecteur.Equipements))
		return 0
	}

	// Pourquoi le collecteur s'était arrêté, et pause s'il plante en boucle
	// (SPEC § 557 à 559).
	installateur := majagent.NewInstallateur(*dossierBin, *chemin)
	suivi := distant.OuvrirMarche(filepath.Dir(*dossierBin), journal)
	defer suivi.Arreter()
	var dire *distant.Lien
	if cfg.Serveur != "" {
		dire = &distant.Lien{Cfg: cfg, Locale: locale, Token: token, Client: client, Journal: journal}
	}
	essai, _ := installateur.EnEssai()
	if !suivi.Patienter(ctx, dire, essai != nil) {
		return 0
	}

	journal.Info("démarrage", "version", version.Complete(), "collecteur", cfg.Nom,
		"destination", cfg.URLMetriques, "equipements", len(cfg.Collecteur.Equipements))
	// Syslog TLS (partie 4) : clé locale, demande de certificat jointe au
	// battement, écoute dès que le certificat est reçu.
	sys, err := collecteur.NouveauSyslog(cfg, token, journal)
	if err != nil {
		journal.Error("syslog désactivé", "erreur", err)
	}
	mesures := collecteur.Collecteurs(cfg)
	csr := ""
	if sys != nil {
		mesures, csr = append(mesures, sys), sys.CSR
	}
	// NetFlow (SPEC § 146) : bande passante par adresse vue par le pare-feu.
	nf, err := collecteur.NouveauNetFlow(cfg, token, journal)
	if err != nil {
		journal.Error("netflow désactivé", "erreur", err)
	}
	if nf != nil {
		mesures = append(mesures, nf)
	}
	a := agent.NouveauAvec(cfg, token, journal, agent.Options{Collecteurs: mesures, Job: collecteur.Job})
	activerTampons(a, sys)
	nf.PartagerRefus(a.RefusToken()) // même suivi du token refusé (A6)
	// « Vérifier maintenant » (SPEC § 108) : essais demandés dans l'interface.
	decl := &collecteur.Declencheurs{Journal: journal}
	groupe := collecteur.NouveauGroupe(a.File(), journal)
	var surPlace atomic.Bool // relance sur place demandée (configuration modifiée, token renouvelé)
	if cfg.Serveur != "" {
		// Direct : processus lus chez le compagnon sans réseau (il voit toute
		// la machine ; le collecteur ne voit que lui-même).
		releveur := direct.Nouveau()
		releveur.SourceProcessus = compagnon.NouveauLecteur().ProcessusDirect
		lien := &distant.Lien{Direct: releveur, Sonder: func(noms []string) { groupe.Presser(); decl.Declencher(noms) }, Cfg: cfg, Locale: locale, Token: token, Client: client, Journal: journal, CSRSyslog: csr,
			Refus:        a.RefusToken(), // token refusé : battement espacé (revue du 29/11, A6)
			Coupures:     a.Coupures(),   // coupures d'envoi signalées (SPEC § 195)
			Empreinte:    config.EmpreinteMachine(""),
			Installateur: installateur,
			Marche:       suivi,
			Redemarrer: func(raison string) {
				journal.Info("redémarrage demandé", "raison", raison)
				surPlace.Store(distant.SurPlace(raison))
				arreter() // arrêt propre ; systemd relance le collecteur
			}}
		go lien.Tourner(ctx)
	}
	ctxEnvoi, arreterEnvoi := context.WithCancel(context.Background())
	defer arreterEnvoi()
	go a.Envoyer(ctxEnvoi)
	sysFini := make(chan struct{})
	go func() {
		if sys != nil {
			sys.Tourner(ctx, ctxEnvoi)
		}
		close(sysFini)
	}()
	// NetFlow : écoute et envoi des résumés (file en mémoire seulement : la
	// minute en cours et les résumés pas encore partis sont perdus à l'arrêt).
	nfFini := make(chan struct{})
	go func() {
		nf.Tourner(ctx)
		close(nfFini)
	}()
	// SNMP v3 et sondes de certificats (partie 5) : lots par équipement.
	relevesFinis := make(chan struct{})
	go func() {
		collecteur.TournerReleves(ctx, cfg, groupe.Envoyer, journal, decl)
		groupe.Vider() // dernier envoi avant l'arrêt
		close(relevesFinis)
	}()
	a.Tourner(ctx)
	<-sysFini // dernier lot syslog mis en file
	<-relevesFinis
	<-nfFini

	journal.Info("arrêt demandé, envoi des derniers lots")
	// Syslog aussi (relecture du 21/11 : le dernier lot, et tout le retard
	// si le serveur était injoignable, était perdu à chaque redémarrage).
	sys.Vider(5 * time.Second)
	a.Vider(5 * time.Second)
	arreterEnvoi()
	// Fin des boucles d'envoi attendue avant de sauver : un lot en cours
	// d'envoi n'est pas aussi écrit sur disque (revue du 29/11, A2).
	finMetriques := a.AttendreFinEnvoi(5 * time.Second)
	if finSyslog := sys.AttendreFinEnvoi(2 * time.Second); !finMetriques || !finSyslog {
		journal.Warn("envoi encore en cours après 5 s : un lot pourra être reçu deux fois")
	}
	sauver(a, sys)
	if surPlace.Load() {
		return relance.Code
	}
	return 0
}

// activerTampons (SPEC § 100, revue du 29/11, A3) : pendant une coupure,
// les lots qui ne tiennent plus en mémoire (8 Mio de métriques, 4 Mio de
// syslog) vont sur disque, et ce qui reste en mémoire à l'arrêt y est
// sauvé (sinon un redémarrage pendant la coupure, par exemple une
// configuration ou une mise à jour reçue au retour du serveur, perdait
// tout). Même code que mirador-agent : 70 % du quota (20 Mio par défaut)
// pour les métriques, 30 % pour le syslog, dans cfg.DossierTampon.
func activerTampons(a *agent.Agent, sys *collecteur.Syslog) {
	a.ActiverTamponDisque()
	sys.ActiverTamponDisque()
	sys.PartagerRefus(a.RefusToken()) // même suivi du token refusé (A6)
}

// sauver : à l'arrêt, APRÈS l'arrêt des envois : métriques et syslog
// encore en mémoire vont sur le tampon disque.
func sauver(a *agent.Agent, sys *collecteur.Syslog) {
	a.Sauver()
	sys.Sauver()
}

// controle : configuration lue et un cycle encodé, sans envoi (lancé par la
// mise à jour sur le nouveau binaire avant de l'activer).
func controle(cfg config.Agent, journal *slog.Logger, sortie io.Writer) int {
	a := agent.NouveauAvec(cfg, "", journal, agent.Options{Collecteurs: collecteur.Collecteurs(cfg), Job: collecteur.Job})
	lot := a.Remplir(time.Now(), true)
	var enc remotewrite.Encoder
	donnees := enc.Encode(nil, lot)
	if lot.Len() == 0 || len(donnees) == 0 || lot.Ignored > 0 {
		fmt.Fprintf(sortie, "self-test ÉCHEC : %d points, %d octets, %d ignorés\n", lot.Len(), len(donnees), lot.Ignored)
		return 1
	}
	fmt.Fprintf(sortie, "self-test OK : %d points, %d octets compressés\n", lot.Len(), len(donnees))
	return 0
}

func niveau(n string) slog.Level {
	var l slog.Level
	if err := l.UnmarshalText([]byte(n)); err != nil {
		return slog.LevelInfo
	}
	return l
}

// lancerCompagnon : service mirador-collector-processus (SPEC § 120.1).
// Aucune configuration, aucun token, aucun réseau : il lit /proc et écrit
// ses relevés dans /run/mirador-processus.
func lancerCompagnon(erreurs io.Writer) int {
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(12 << 20)
	}
	journal := slog.New(slog.NewTextHandler(erreurs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	ctx, arreter := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer arreter()
	journal.Info("compagnon des processus : démarrage", "version", version.Complete())
	c := &compagnon.Compagnon{Sortie: compagnon.DossierSortie, Repere: compagnon.RepereDirect, Proc: "/proc", Journal: journal}
	if err := c.Tourner(ctx); err != nil {
		journal.Error("compagnon des processus", "erreur", err)
		return 1
	}
	return 0
}

// chercherDHCP : service mirador-collector-dhcp (SPEC § 409), lancé par son
// timer. Aucune configuration, aucun token : il demande qui distribue des
// adresses, écrit la réponse dans /run/mirador-dhcp et s'arrête.
func chercherDHCP(erreurs io.Writer) int {
	ctx, arreter := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer arreter()
	f, err := dhcpvu.Chercher(ctx)
	if err == nil && ctx.Err() == nil {
		err = f.Ecrire(dhcpvu.DossierSortie)
	}
	if err != nil {
		fmt.Fprintf(erreurs, "recherche des serveurs DHCP : %v\n", err)
		return 1
	}
	for _, e := range f.Echecs {
		fmt.Fprintf(erreurs, "recherche des serveurs DHCP : interface %s : échec (%s)\n", e.Interface, e.Motif)
	}
	fmt.Fprintf(erreurs, "serveurs DHCP : %d réponse(s) sur %d interface(s)\n", len(f.Serveurs), len(f.Interfaces))
	return 0
}

// optionsDiagnostic : mêmes réglages que le service (proxy, autorités,
// empreinte, capacités).
func optionsDiagnostic(cfg config.Agent) diagnostic.Options {
	return diagnostic.Options{Produit: "mirador-collector", Serveur: cfg.Serveur, URLMetriques: cfg.URLMetriques,
		FichierToken: cfg.FichierToken, FichierJeton: cfg.FichierJeton, DossierTampon: cfg.DossierTampon,
		Empreinte: config.EmpreinteMachine(""), Capacites: distant.Capacites, Transport: envoi.TransportServeur()}
}
