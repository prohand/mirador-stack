// SPDX-License-Identifier: GPL-3.0-or-later

// mirador-agent : agent de supervision de mirador-stack.
//
// Il lit /proc et /sys, et envoie ses métriques en HTTPS (sortant uniquement).
// Il n'ouvre aucun port et n'exécute aucun ordre reçu (SPEC.md § 6).
//
// Utilisation :
//
//	mirador-agent                      démarre (config /etc/mirador-agent/agent.conf)
//	mirador-agent -config FICHIER      autre fichier de configuration
//	mirador-agent -verifier            vérifie la configuration et le token, puis s'arrête
//	mirador-agent -diagnostic          teste la liaison avec le serveur (DNS, TCP, TLS,
//	                                   token, heure, tampon) et dit ce qui bloque
//	mirador-agent -une-fois            fait une collecte, l'affiche, n'envoie rien
//	mirador-agent -self-test           collecte + encodage à vide ; code 0 si tout va bien
//	mirador-agent -retour-arriere      remet la version précédente (mise à jour ratée ;
//	                                   lancé par l'unité mirador-agent-retour, partie 7)
//	mirador-agent -collecte-root       assistant root : pare-feu, SMART, certificats
//	                                   (lancé par le timer mirador-agent-root, voir SPEC § 6.4)
//	mirador-agent -version             affiche la version
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"mirador-stack/internal/agent"
	"mirador-stack/internal/agent/collect"
	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/diagnostic"
	"mirador-stack/internal/agent/distant"
	"mirador-stack/internal/agent/envoi"
	"mirador-stack/internal/agent/majagent"
	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/agent/racine"
	"mirador-stack/internal/agent/remotewrite"
	"mirador-stack/internal/agent/veille"
	"mirador-stack/internal/gardien"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/relance"
	"mirador-stack/internal/version"
)

func main() {
	// Sous Windows, lancé par le gestionnaire de services : boucle du service
	// (service_windows.go) ; ailleurs, rien.
	if code, ok := lancerService(os.Args[1:]); ok {
		os.Exit(code)
	}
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
	return lancerAvec(context.Background(), args, sortie, erreurs)
}

// lancerAvec : l'arrêt de ctx arrête l'agent comme SIGTERM (service Windows).
func lancerAvec(ctx context.Context, args []string, sortie, erreurs io.Writer) int {
	if len(args) > 0 && args[0] == "-msi" {
		// Lancé par le paquet MSI Windows (msi.go), jamais par le serveur.
		return lancerMSI(args[1:], sortie, erreurs)
	}
	fs := flag.NewFlagSet("mirador-agent", flag.ContinueOnError)
	fs.SetOutput(erreurs)
	chemin := fs.String("config", filepath.Join(config.DossierConfig, "agent.conf"), "fichier de configuration")
	verifier := fs.Bool("verifier", false, "vérifier la configuration et le token, puis s'arrêter")
	diag := fs.Bool("diagnostic", false, "tester la liaison avec le serveur (DNS, TLS, token, heure) et dire ce qui bloque")
	uneFois := fs.Bool("une-fois", false, "faire une collecte et l'afficher, sans rien envoyer")
	selfTest := fs.Bool("self-test", false, "collecte et encodage de contrôle, sans envoi")
	collecteRoot := fs.Bool("collecte-root", false, "assistant root : mesures réservées à root, écrites dans /run/mirador-agent")
	retourArriere := fs.Bool("retour-arriere", false, "remettre la version précédente de l'agent (mise à jour en échec)")
	dossierBin := fs.String("dossier-bin", filepath.Join(config.DossierEtat, "bin"), "dossier des binaires de l'agent (mise à jour)")
	afficherVersion := fs.Bool("version", false, "afficher la version")
	actionService := fs.String("service", "", "Windows : « installer » ou « desinstaller » le service (administrateur)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *actionService != "" {
		// Action locale lancée par l'administrateur (installateur PowerShell),
		// jamais par le serveur.
		if err := gererService(*actionService, *chemin); err != nil {
			fmt.Fprintf(erreurs, "service : %v\n", err)
			return 1
		}
		fmt.Fprintf(sortie, "service : %s fait\n", *actionService)
		return 0
	}
	if *afficherVersion {
		fmt.Fprintln(sortie, "mirador-agent", version.Complete())
		return 0
	}
	if *retourArriere {
		// Action locale uniquement (déclenchée par systemd sur cette machine),
		// jamais par le serveur.
		if err := majagent.NewInstallateur(*dossierBin, *chemin).RetourArriere("le nouvel agent ne démarre pas"); err != nil {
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

	// Plafond mémoire souple du ramasse-miettes, si systemd ne l'a pas déjà
	// fixé par GOMEMLIMIT (SPEC.md § 6.1).
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(25 << 20)
	}

	locale, err := config.LireFichier(*chemin)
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
	// Avec mirador-server : dernière configuration distante reçue (sur disque).
	// Pas pour l'assistant root : ce fichier est modifiable par l'agent (revue
	// de sécurité du 11/11). Root n'en lit qu'une clé, les chemins de
	// certificats, revérifiés avec des règles strictes (SPEC.md § 21.3).
	cfg := locale
	if !*collecteRoot {
		cfg = distant.ConfigAuDemarrage(locale, journal)
	}
	// Proxy sortant (MIRADOR_PROXY ou interface, SPEC § 174), avant tout
	// échange avec le serveur.
	distant.ReglerProxy(cfg.Proxy)

	if *collecteRoot {
		// Pas de token ni de réseau : l'assistant écrit seulement un fichier.
		if err := racine.Executer(cfg, time.Now()); err != nil {
			fmt.Fprintf(erreurs, "assistant root : %v\n", err)
			return 1
		}
		return 0
	}

	if *diag {
		// Diagnostic de la liaison (SPEC § 194) : lancé à la main par
		// l'administrateur ; une seule requête, en lecture.
		return diagnostic.Ecrire(sortie, "mirador-agent", diagnostic.Lancer(ctx, optionsDiagnostic(cfg)))
	}
	if *uneFois || *selfTest {
		return collecteDeControle(cfg, journal, sortie, *uneFois)
	}

	ctxCollecte, arreterCollecte := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer arreterCollecte()
	envoi.PartagerConnexion() // une seule connexion vers le serveur
	client := distant.NouveauClient()

	// Premier démarrage avec un jeton d'enrôlement : on attend l'approbation
	// dans l'interface, puis le token définitif est écrit.
	if distant.AEnroler(cfg) {
		if *verifier {
			fmt.Fprintln(sortie, "configuration valide ; enrôlement à faire au démarrage (jeton présent)")
			return 0
		}
		if err := distant.EnrolerAvecJeton(ctxCollecte, cfg, client, journal); err != nil {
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
		fmt.Fprintf(sortie, "configuration et token valides (machine %s, site %s, env %s)\n", cfg.Nom, cfg.Site, cfg.Env)
		return 0
	}

	// Pourquoi l'agent s'était arrêté, et pause s'il plante en boucle (SPEC
	// § 557 à 559). Seulement ici : -verifier ou -une-fois, lancés à la main,
	// ne touchent pas au suivi de l'agent en marche.
	suivi := distant.OuvrirMarche(filepath.Dir(*dossierBin), journal)
	defer suivi.Arreter()
	if !suivi.Patienter(ctxCollecte, lienPourDire(cfg, locale, token, client, journal), enEssai(installateur(*dossierBin, *chemin))) {
		return 0
	}

	journal.Info("démarrage", "version", version.Complete(), "machine", cfg.Nom,
		"destination", cfg.URLMetriques, "intervalle", cfg.Intervalle.String())

	a := agent.Nouveau(cfg, token, journal)
	a.ActiverTamponDisque() // coupures réseau : lots gardés sur disque (SPEC § 100)
	// Pannes vues tout de suite (SPEC § 98) : relevé immédiat, et le serveur
	// est prévenu (s'il est connu).
	veilleur := &veille.Veilleur{Conteneur: collect.Conteneur() != "", Systemd: cfg.Systemd, Journal: journal, Garder: gardeServices(cfg),
		Signaler: func(e protocole.EvenementAgent) { reveillerPour(a, e) }}
	// Conteneurs vus en direct (SPEC § 185) : seulement si leurs métriques
	// sont relevées (sinon le relevé immédiat n'apprendrait rien).
	if cfg.Docker != "" && cfg.DockerMetriques {
		veilleur.Docker = cfg.Docker
	}
	var surPlace atomic.Bool // relance sur place demandée (configuration modifiée, token renouvelé)
	if cfg.Serveur != "" {
		lien := &distant.Lien{Cfg: cfg, Locale: locale, Token: token, Client: client, Journal: journal,
			Empreinte:    config.EmpreinteMachine(""),
			Installateur: installateur(*dossierBin, *chemin),
			Redemarrer: func(raison string) {
				journal.Info("redémarrage demandé", "raison", raison)
				surPlace.Store(distant.SurPlace(raison))
				arreterCollecte() // arrêt propre ; systemd relance l'agent
			},
			Verifier: a.VerifierMaintenant,
			Marche:   suivi,
			// Token refusé : battement espacé lui aussi (revue du 29/11, A6).
			Refus: a.RefusToken(),
			// Coupures d'envoi signalées au retour de la liaison (SPEC § 195).
			Coupures: a.Coupures(),
			// Trafic web en direct (SPEC § 219, lot 2).
			Conteneurs: a.ReleveConteneurs, // SPEC § 526
			Web:        a.ReleveWeb, FiltreWeb: a.FiltreWeb, HeuresWeb: a.HeuresWeb, HeuresWebRecues: a.HeuresWebRecues,
			ErreursWeb: a.ErreursWeb, GarderErreursWeb: a.GarderErreursWeb,
			AttaquesWeb: a.AttaquesWeb, GarderAttaquesWeb: a.GarderAttaquesWeb}
		go lien.Tourner(ctxCollecte)
		// Connexions SSH réussies (demande du 27/11) : seulement envoyées,
		// pas de relevé immédiat.
		a.SignalerConnexions(func(e protocole.EvenementAgent) { lien.Signaler(ctxCollecte, e) })
		veilleur.Signaler = func(e protocole.EvenementAgent) {
			if e.Type == protocole.EvenementDockerEtat { // démarrage, arrêt normal : courant
				journal.Debug("vu en direct", "type", e.Type, "objet", e.Objet, "texte", e.Texte)
			} else {
				journal.Info("vu en direct", "type", e.Type, "objet", e.Objet, "texte", e.Texte)
			}
			lien.Signaler(ctxCollecte, e) // envoi en arrière-plan, parti avant le relevé
			reveillerPour(a, e)
		}
	}
	if runtime.GOOS != "windows" { // /proc et systemd : rien à surveiller sous Windows
		go gardien.Lancer(ctxCollecte, "pannes vues en direct", veilleur.Tourner)
	}
	ctxEnvoi, arreterEnvoi := context.WithCancel(context.Background())
	defer arreterEnvoi()

	go a.Envoyer(ctxEnvoi)
	go agent.TournerDisquesPVE(ctxCollecte, cfg, journal) // nœud Proxmox seulement
	logsFinis := make(chan struct{})
	go func() {
		a.TournerLogs(ctxCollecte, ctxEnvoi)
		close(logsFinis)
	}()
	a.Tourner(ctxCollecte)
	<-logsFinis // dernier lot de logs mis en file

	// Arrêt demandé : on laisse 5 s pour envoyer ce qui reste.
	journal.Info("arrêt demandé, envoi des derniers lots")
	a.Vider(5 * time.Second)
	arreterEnvoi()
	// Fin des boucles d'envoi attendue avant Sauver : un lot en cours
	// d'envoi n'est pas aussi écrit sur disque (revue du 29/11, A2).
	if !a.AttendreFinEnvoi(5 * time.Second) {
		journal.Warn("envoi encore en cours après 5 s : un lot pourra être reçu deux fois")
	}
	a.Sauver()
	// Bilan (revue du 29/11, A7) : avec le tampon disque, la file en
	// mémoire est toujours vide ici ; on dit ce qui attend sur disque.
	bilan := a.Bilan()
	if bilan.DisqueMetriques+bilan.DisqueLogs > 0 {
		journal.Info("arrêt : lots gardés sur disque, envoyés au prochain démarrage",
			"metriques", bilan.DisqueMetriques, "logs", bilan.DisqueLogs)
	}
	if bilan.Perdus > 0 {
		journal.Warn("arrêt avec des lots non envoyés (perdus)", "lots", bilan.Perdus)
	}
	if surPlace.Load() {
		return relance.Code
	}
	return 0
}

// lienPourDire : de quoi envoyer un message au serveur avant le vrai
// démarrage (nil : agent sans mirador-server).
func lienPourDire(cfg, locale config.Agent, token string, client *http.Client, journal *slog.Logger) *distant.Lien {
	if cfg.Serveur == "" {
		return nil
	}
	return &distant.Lien{Cfg: cfg, Locale: locale, Token: token, Client: client, Journal: journal}
}

// enEssai : une nouvelle version vient d'être installée et n'est pas encore
// confirmée.
func enEssai(i *majagent.Installateur) bool {
	if i == nil {
		return false
	}
	e, _ := i.EnEssai()
	return e != nil
}

// collecteDeControle fait une collecte sans envoi. Avec afficher, elle écrit
// les points au format texte Prometheus (pour comparer avec node_exporter).
func collecteDeControle(cfg config.Agent, journal *slog.Logger, sortie io.Writer, afficher bool) int {
	a := agent.Nouveau(cfg, "", journal)
	lot := a.Remplir(time.Now(), true)
	var enc remotewrite.Encoder
	donnees := enc.Encode(nil, lot)
	if afficher {
		if err := ecrireTexte(sortie, lot); err != nil {
			return 1
		}
		return 0
	}
	if lot.Len() < 10 || len(donnees) == 0 || lot.Ignored > 0 {
		fmt.Fprintf(sortie, "self-test ÉCHEC : %d points, %d octets, %d ignorés\n", lot.Len(), len(donnees), lot.Ignored)
		return 1
	}
	fmt.Fprintf(sortie, "self-test OK : %d points, %d octets compressés\n", lot.Len(), len(donnees))
	return 0
}

// ecrireTexte affiche un lot au format texte Prometheus, trié.
func ecrireTexte(w io.Writer, b *metrics.Batch) error {
	lignes := make([]string, 0, b.Len())
	for i := range b.Samples {
		s := &b.Samples[i]
		var sb strings.Builder
		sb.WriteString(s.Name)
		sep := "{"
		for _, l := range append(append([]metrics.Label{}, b.Common...), s.Labels[:s.N]...) {
			if l.Value == "" {
				continue
			}
			sb.WriteString(sep + l.Name + `="` + strings.ReplaceAll(l.Value, `"`, `\"`) + `"`)
			sep = ","
		}
		if sep == "," {
			sb.WriteString("}")
		}
		sb.WriteString(" " + strconv.FormatFloat(s.Value, 'g', -1, 64))
		lignes = append(lignes, sb.String())
	}
	sort.Strings(lignes)
	bw := bufio.NewWriter(w)
	for _, l := range lignes {
		if _, err := bw.WriteString(l + "\n"); err != nil {
			return err
		}
	}
	return bw.Flush()
}

func niveau(n string) slog.Level {
	var l slog.Level
	if err := l.UnmarshalText([]byte(n)); err != nil {
		return slog.LevelInfo
	}
	return l
}

// gardeServices : services dont la panne est signalée tout de suite (mêmes
// choix que le collecteur systemd : validation un par un si elle est active).
func gardeServices(cfg config.Agent) func(string) bool {
	if !cfg.SystemdValidation {
		return nil
	}
	suivis := map[string]bool{}
	for _, n := range cfg.SystemdSurveiller {
		suivis[n] = true
	}
	return func(u string) bool { return suivis[u] }
}

// installateur : mises à jour automatiques de l'agent, sous Linux seulement
// pour l'instant (Windows, SPEC § 168 : remplacement d'un service en marche
// à faire en v2 ; FreeBSD, SPEC § 175 : pas de version signée publiée).
func installateur(dossierBin, chemin string) *majagent.Installateur {
	if runtime.GOOS != "linux" {
		return nil
	}
	return majagent.NewInstallateur(dossierBin, chemin)
}

// reveillerPour : relevé immédiat après un événement de la veille ; un
// événement Docker fait lire Docker aussi (SPEC § 185).
func reveillerPour(a *agent.Agent, e protocole.EvenementAgent) {
	if e.Type == protocole.EvenementDocker || e.Type == protocole.EvenementDockerEtat {
		a.ReveillerDocker()
		return
	}
	a.Reveiller()
}

// optionsDiagnostic : mêmes réglages que le service (proxy, autorités,
// empreinte, capacités).
func optionsDiagnostic(cfg config.Agent) diagnostic.Options {
	return diagnostic.Options{Produit: "mirador-agent", Serveur: cfg.Serveur, URLMetriques: cfg.URLMetriques,
		FichierToken: cfg.FichierToken, FichierJeton: cfg.FichierJeton, DossierTampon: cfg.DossierTampon,
		Empreinte: config.EmpreinteMachine(""), Capacites: distant.Capacites, Transport: envoi.TransportServeur()}
}
