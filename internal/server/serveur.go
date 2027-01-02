// SPDX-License-Identifier: GPL-3.0-or-later

// Package server assemble mirador-server : fichier de démarrage, base,
// migrations, écoutes HTTP, réception et stockage des données des machines.
// Commandes d'administration : commandes.go.
package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mirador-stack/internal/durees"
	"mirador-stack/internal/gardien"
	"mirador-stack/internal/server/charge"
	"mirador-stack/internal/server/direct"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/prometheus/prometheus/storage"

	"mirador-stack/internal/majserveur"
	"mirador-stack/internal/marche"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/annonces"
	"mirador-stack/internal/server/attaques"
	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/certsyslog"
	"mirador-stack/internal/server/changements"
	"mirador-stack/internal/server/config"
	"mirador-stack/internal/server/console"
	"mirador-stack/internal/server/crowdsec"
	"mirador-stack/internal/server/cve"
	"mirador-stack/internal/server/cyber"
	"mirador-stack/internal/server/dnspublic"
	"mirador-stack/internal/server/domaines"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/fluxbloques"
	"mirador-stack/internal/server/geoip"
	"mirador-stack/internal/server/habitudes"
	"mirador-stack/internal/server/heuresure"
	"mirador-stack/internal/server/imagesdocker"
	"mirador-stack/internal/server/ingestion"
	"mirador-stack/internal/server/ipam"
	"mirador-stack/internal/server/logalertes"
	"mirador-stack/internal/server/malveillants"
	"mirador-stack/internal/server/messagerie"
	"mirador-stack/internal/server/modeles"
	"mirador-stack/internal/server/motifs"
	"mirador-stack/internal/server/notif"
	"mirador-stack/internal/server/pangolin"
	"mirador-stack/internal/server/paquets"
	"mirador-stack/internal/server/portsinternet"
	"mirador-stack/internal/server/rapportsmail"
	"mirador-stack/internal/server/sauvegarde"
	"mirador-stack/internal/server/stockage"
	"mirador-stack/internal/server/stockage/journaux"
	"mirador-stack/internal/server/stockage/metriques"
	"mirador-stack/internal/server/trafic"
	"mirador-stack/internal/server/transparence"
	"mirador-stack/internal/server/web"
	essais "mirador-stack/internal/sondes"
	"mirador-stack/internal/version"
)

// NiveauJournal : niveau du journal du serveur (Info par défaut), changé à
// chaud par le « mode debug temporaire » de l'interface.
var NiveauJournal slog.LevelVar

// Serveur : état du serveur en marche.
type Serveur struct {
	sondesBasses sondesBasses // sondes en échec (réveil des alertes, sondes_reveil.go)
	annonces     *annonces.Centre
	revenues     revenues // machines muettes qui reviennent (annonces_serveur.go)

	redim   chan struct{} // taille du parc changée dans l'interface (parc.go)
	cfg     config.Serveur
	cle     []byte // clé de chiffrement des secrets (jamais journalisée)
	db      *sql.DB
	web     *web.Serveurs
	journal *slog.Logger
	debut   time.Time

	ing       *ingestion.Ingestion
	flotte    *flotte.Flotte
	direct    *direct.Hub // relevés en direct des pages des machines (SPEC § 97)
	planif    *sauvegarde.Planificateur
	admin     *http.Server // socket Unix de consultation (admin.go)
	arretFond context.CancelFunc
	finFond   chan struct{}
	met       *metriques.Moteur // métriques (TSDB brute + agrégats)
	jx        *journaux.Moteur  // logs (segments zstd)
	alertes   *alertes.Moteur   // règles et alertes (étape 4)
	aiguille  *notif.Aiguilleur // regroupement, sourdine (étape 4)
	postier   *notif.Postier    // canaux, bascule, file d'attente, heartbeat
	console   *console.Console  // interface web (étape 5)
	geo       *geoip.Base       // pays des adresses (flux bloqués), base DB-IP mensuelle
	reseaux   *geoip.Base       // hébergeur des adresses de la liste de blocage (SPEC § 326)
	vus       vusParNom         // dernières données par machine (SPEC § 46)
	motifs    *motifs.Registre  // motifs des logs (SPEC § 52)
	habitudes *habitudes.Suivi  // « inhabituel pour cette heure-ci » (SPEC § 190)
	flux      *fluxbloques.Flux
	cyber     *cyber.Suivi // comptes et droits lus dans les logs (SPEC § 345)
	// Idées de SIEM (SPEC § 352 à 360).
	evenements   *cyber.Evenements
	attaques     *attaques.Direct
	logAlertes   *logalertes.Suivi
	malveillants *malveillants.Liste
	certificats  *transparence.Suivi  // certificats publics (SPEC § 395)
	images       *imagesdocker.Suivi  // images Docker plus récentes (SPEC § 400)
	ports        *portsinternet.Suivi // SPEC § 367
	dns          *dnspublic.Suivi     // SPEC § 372 et 373
	domaines     *domaines.Suivi      // SPEC § 393 et 470
	mail         *messagerie.Parc     // SPEC § 375 et 379
	pangolin     *pangolin.Suivi      // SPEC § 411
	crowdsec     *crowdsec.Suivi      // SPEC § 504
	rapports     *rapportsmail.Suivi  // SPEC § 381
	dbFlux       [2]*sql.DB           // flux.db (entrants, SPEC § 135) et flux-sortants.db (§ 136)
	// trafic : bande passante par adresse (résumés NetFlow des collecteurs,
	// demande du 30/11), rangée dans la base principale.
	trafic  *trafic.Recepteur
	gardien *gardien.Gardien // tâches relancées après une erreur (SPEC § 552)
	marche  *marche.Suivi    // arrêts de Mirador (SPEC § 553)
	arret   *marche.Arret    // celui qui vient de finir
	// Messages déjà envoyés sur l'heure du serveur (prevenirHeure, une seule boucle).
	heureDite, futurDit bool
}

// Chemins dans le dossier des données.
func (s *Serveur) chemin(nom string) string { return filepath.Join(s.cfg.Donnees, nom) }

// aDesRegles : des règles d'alerte sont déjà en base.
func (s *Serveur) aDesRegles(ctx context.Context) bool {
	var n int
	return s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM regles)`).Scan(&n) == nil && n == 1
}

// Demarrer ouvre la base, applique les migrations, ouvre le stockage et les
// écoutes.
func Demarrer(ctx context.Context, cfg config.Serveur, journal *slog.Logger) (*Serveur, error) {
	cle, err := config.LireCle(cfg.FichierCle)
	if err != nil {
		return nil, fmt.Errorf("clé des secrets : %w", err)
	}
	s := &Serveur{cfg: cfg, cle: cle, journal: journal, debut: time.Now()}

	// Heure du serveur : comparée à la dernière connue avant que quoi que ce
	// soit ne soit rangé ou effacé (SPEC § 625).
	heuresure.Nouveau(marche.DerniereHeure(cfg.Donnees), journal.With("composant", "heure")).Installer()

	// Ce qui est déjà ouvert, à refermer si la suite du démarrage échoue
	// (dans l'ordre inverse de l'ouverture, comme Arreter).
	var ouverts []func() error
	echec := func(err error) (*Serveur, error) {
		for i := len(ouverts) - 1; i >= 0; i-- {
			err = errors.Join(err, ouverts[i]())
		}
		return nil, err
	}

	if err := base.DossierTemporaire(cfg.Donnees); err != nil {
		return nil, err
	}
	if s.db, err = base.Ouvrir(s.chemin("mirador.db")); err != nil {
		return nil, fmt.Errorf("base : %w", err)
	}
	ouverts = append(ouverts, s.db.Close)
	if base.Exclusive(ctx, s.db) {
		s.journal.Error("disque plein : base ouverte sans pouvoir écrire. Les alertes partent, mais rien n'est enregistré. Libérez de la place, puis redémarrez le serveur")
	}
	copie, err := base.Migrer(ctx, s.db, s.chemin("sauvegardes"))
	if err != nil {
		return echec(err)
	}
	if copie != "" {
		journal.Info("base migrée ; copie d'avant migration gardée", "copie", copie)
	}
	v, _ := base.Version(ctx, s.db)
	// Adresses gardées entières par une version d'avant (SPEC § 304) : avant
	// le moteur d'alertes, qui relit les textes des alertes en cours.
	if n, err := nettoyerAdresses(ctx, s.db, heuresure.Maintenant()); err != nil {
		journal.Warn("nettoyage des adresses gardées : refait au prochain démarrage", "erreur", err)
	} else if n > 0 {
		journal.Info("adresses gardées avec identifiants ou requête : nettoyées (SPEC § 304)", "lignes", n)
	}

	// Stockage : durées réglées dans l'interface, lues AVANT l'ouverture, qui
	// efface ce qui dépasse (SPEC § 612).
	rm, rl, err := console.ReglagesStockage(ctx, s.db)
	if err != nil {
		journal.Error("réglage de conservation illisible : rien n'est effacé en attendant", "erreur", err)
	}
	if s.met, err = metriques.Ouvrir(metriques.Options{Dossier: s.chemin("metriques"), Reglages: rm,
		Journal: journal.With("composant", "metriques")}); err != nil {
		return echec(fmt.Errorf("stockage des métriques : %w", err))
	}
	ouverts = append(ouverts, s.met.Fermer)
	if s.jx, err = journaux.Ouvrir(journaux.Options{Dossier: s.chemin("logs"), Reglages: rl,
		Journal: journal.With("composant", "logs")}); err != nil {
		return echec(fmt.Errorf("stockage des logs : %w", err))
	}
	ouverts = append(ouverts, s.jx.Fermer)

	// Alertes : règles mirador posées une fois, puis moteur (règles relues
	// à chaud quand elles changent en base).
	// Règles renommées (SPEC § 65) : avant de poser les défauts, sinon la
	// règle serait posée une seconde fois sous son nouveau nom.
	if n, err := alertes.RenommerRegles(ctx, s.db, heuresure.Maintenant()); err != nil {
		journal.Warn("renommage des règles", "erreur", err)
	} else if n > 0 {
		journal.Info("règles d'alerte renommées (SPEC § 65)", "nombre", n)
	}
	// Règle VMSansSauvegarde : invités exclus écartés (retour du 25/11).
	if ok, err := alertes.MettreAJourVMSansSauvegarde(ctx, s.db, heuresure.Maintenant()); err != nil {
		s.journal.Warn("règle VMSansSauvegarde non mise à jour", "erreur", err)
	} else if ok {
		s.journal.Info("règle VMSansSauvegarde : invités exclus écartés")
	}
	// Disque plein : le serveur démarre quand même avec les règles déjà en
	// base, sinon plus aucune alerte ne part (SPEC § 625).
	if n, err := alertes.PoserDefauts(ctx, s.db, heuresure.Maintenant()); base.DisquePlein(err) && s.aDesRegles(ctx) {
		s.journal.Error("disque plein : règles par défaut non mises à jour", "erreur", err)
	} else if err != nil {
		return echec(fmt.Errorf("règles par défaut : %w", err))
	} else if n > 0 {
		journal.Info("règles d'alerte Mirador ajoutées", "nombre", n)
	}
	// Règles au défaut connu (SPEC § 45) : expression corrigée.
	if n, err := alertes.CorrigerRegles(ctx, s.db, heuresure.Maintenant()); err != nil {
		journal.Warn("correction des règles", "erreur", err)
	} else if n > 0 {
		journal.Info("règles d'alerte corrigées (SPEC § 45)", "nombre", n)
	}
	// Intervalles de collecte au-delà de 1 min (SPEC § 245) : ramenés à 1 min.
	if p, err := flotte.CorrigerIntervalles(ctx, s.db, heuresure.Maintenant()); err != nil {
		journal.Warn("correction des intervalles de collecte", "erreur", err)
	} else if len(p) > 0 {
		journal.Info("intervalle de collecte ramené à 1 min (au-delà, courbes et alertes faussées)", "portees", strings.Join(p, ", "))
	}
	// Équipements renommés avant la revue du 25/12 : leurs relevés portaient
	// encore l'ancien nom et n'étaient plus faits.
	if l, err := flotte.ReparerReleves(ctx, s.db, heuresure.Maintenant()); err != nil {
		journal.Warn("relevés des équipements renommés", "erreur", err)
	} else if len(l) > 0 {
		journal.Info("relevés repris au nouveau nom des équipements renommés", "equipements", strings.Join(l, ", "))
	}
	// Modèles personnels (SPEC § 24.11) : chargés avant leurs règles ; un
	// modèle abîmé est laissé de côté (journal), les autres servent.
	if err := modeles.ChargerPerso(ctx, s.db); err != nil {
		journal.Warn("modèles personnels", "erreur", err)
	}
	// Règles des modèles de surveillance (SPEC § 24, § 27) : gérées par les
	// modèles, remises à jour à chaque démarrage (choix « active » gardé).
	if n, err := modeles.Synchroniser(ctx, s.db, "mirador", heuresure.Maintenant()); base.DisquePlein(err) && s.aDesRegles(ctx) {
		s.journal.Error("disque plein : règles des modèles non mises à jour", "erreur", err)
	} else if err != nil {
		return echec(fmt.Errorf("règles des modèles : %w", err))
	} else if n > 0 {
		journal.Info("règles des modèles de surveillance mises à jour", "nombre", n)
	}
	s.vus.recharger(ctx, s)
	if s.alertes, err = alertes.Nouveau(ctx, alertes.Options{DB: s.db, Donnees: s.met.Requetes(), DerniereDonnee: s.derniereDonnee,
		Journal: journal.With("composant", "alertes"), Remplacees: modeles.EstRemplacee, Sondes: s.nomsSondes, Machines: s.nomsMachines,
		MesureServeur: ingestion.NomReserve}); err != nil {
		return echec(fmt.Errorf("moteur d'alertes : %w", err))
	}
	if _, err := notif.PoserDefauts(ctx, s.db, heuresure.Maintenant()); base.DisquePlein(err) {
		s.journal.Error("disque plein : inhibitions par défaut non posées", "erreur", err)
	} else if err != nil {
		return echec(fmt.Errorf("inhibitions par défaut : %w", err))
	}
	// Un canal au réglage invalide ne bloque plus le démarrage (SPEC § 181
	// (revue du 10/12)) : le postier démarre sans lui et le signale (journal,
	// état « en panne » du canal, message par les autres canaux).
	if s.postier, err = notif.NouveauPostier(ctx, notif.OptionsPostier{DB: s.db, Cle: cle,
		Journal: journal.With("composant", "canaux"), DerniereEvaluationOK: s.alertes.DerniereEvaluationOK,
		PanneStockage: s.panneStockage,
		// L'aiguilleur est créé juste après (il a besoin du postier).
		RaisonSourdine: func(a *alertes.Alerte) string {
			if s.aiguille == nil {
				return ""
			}
			return s.aiguille.RaisonSourdine(a)
		}}); err != nil {
		return echec(fmt.Errorf("canaux de notification : %w", err))
	}
	lecteurRaison := alertes.NouveauLecteur(s.met.Requetes(), journal.With("composant", "raisons"))
	if s.aiguille, err = notif.Nouveau(ctx, notif.Options{DB: s.db, EnCours: s.alertes.EnCours,
		Envoyeur: s.postier, Journal: journal.With("composant", "notifications"), Logs: chercheurExtraits(s.jx),
		Changement: s.dernierChangement, Conteneurs: s.chercheurConteneurs(),
		// Raison précise d'une sonde en échec (SPEC § 224.9).
		Raison: func(ctx context.Context, a *alertes.Alerte) string {
			return lecteurRaison.RaisonAlerte(ctx, a, heuresure.Maintenant())
		},
		// Courant vraiment revenu, ou onduleur muet (SPEC § 436).
		Onduleur: func(ctx context.Context, machine string, avant time.Time) notif.EtatOnduleur {
			return etatOnduleur(ctx, lecteurRaison, machine, avant, heuresure.Maintenant())
		}}); err != nil {
		return echec(fmt.Errorf("notifications : %w", err))
	}
	s.gardien = &gardien.Gardien{Journal: journal.With("composant", "gardien"), Prevenir: s.prevenirIncident}
	s.gardien.Installer()
	s.annonces = annonces.Nouveau() // pages ouvertes prévenues (SPEC § 524)
	s.alertes.DefinirRecepteur(s.annonceur(s.aiguille))

	// Registre des motifs de logs (SPEC § 52) : toutes les lignes reçues.
	if s.motifs, err = motifs.OuvrirRegistre(ctx, s.db, journal.With("composant", "motifs"), heuresure.Maintenant()); err != nil {
		return echec(fmt.Errorf("registre des motifs : %w", err))
	}
	// Flux bloqués par les pare-feu (SPEC § 135) : base à part (flux.db),
	// hors sauvegardes (compteurs seulement, refaits au fil de l'eau).
	s.geo = &geoip.Base{Dossier: s.chemin("geoip"), Journal: journal.With("composant", "geoip")}
	s.reseaux = &geoip.Base{Dossier: s.chemin("geoip"), Journal: journal.With("composant", "geoip"), Reseaux: true}
	var magasins [2]*fluxbloques.Magasin
	for i, nom := range []string{"flux.db", "flux-sortants.db"} {
		if s.dbFlux[i], err = base.Ouvrir(s.chemin(nom)); err != nil {
			return echec(fmt.Errorf("base des flux bloqués (%s) : %w", nom, err))
		}
		ouverts = append(ouverts, s.dbFlux[i].Close)
		if magasins[i], err = fluxbloques.Nouveau(ctx, fluxbloques.Options{DB: s.dbFlux[i], Pays: s.geo.Pays, Detail: i == 0,
			Journal: journal.With("composant", "flux", "base", nom)}); err != nil {
			return echec(fmt.Errorf("flux bloqués : %w", err))
		}
	}
	s.flux = fluxbloques.NouveauFlux(magasins[0], magasins[1])
	s.attaques = attaques.Nouveau(nil) // grand écran « Attaques en direct » (SPEC § 510)
	s.evenements = &cyber.Evenements{DB: s.db, Journal: journal.With("composant", "cyber")}
	s.cyber = &cyber.Suivi{Evenements: s.evenements, Apres: s.apresBureau}
	s.logAlertes = &logalertes.Suivi{}
	// Listes publiques d'adresses malveillantes (SPEC § 356) : rien n'est
	// demandé dehors tant que le réglage est décoché.
	s.ports = &portsinternet.Suivi{DB: s.db, Journal: journal.With("composant", "ports-internet"), EnEcoute: s.portsEnEcoute}
	// Messagerie (SPEC § 375, 379 et 381) : bases à part, hors sauvegardes.
	s.pangolin = &pangolin.Suivi{DB: s.db, Cle: cle, Journal: journal.With("composant", "pangolin"),
		ApresChange: func() { s.annonces.Dire(annonces.Tunnels, "") }}
	if err := s.pangolin.Synchroniser(ctx); err != nil {
		journal.Warn("pangolin : serveurs", "erreur", err)
	}
	// CrowdSec (SPEC § 504) : base à part, hors sauvegardes.
	dbCrowdsec, err := base.Ouvrir(s.chemin("crowdsec.db"))
	if err != nil {
		return echec(fmt.Errorf("base de CrowdSec (crowdsec.db) : %w", err))
	}
	ouverts = append(ouverts, dbCrowdsec.Close)
	s.crowdsec = &crowdsec.Suivi{DB: dbCrowdsec, Reglages: s.db, Cle: cle, Journal: journal.With("composant", "crowdsec")}
	s.crowdsec.ApresAlertes = s.apresAlertesCrowdsec
	s.crowdsec.ApresChange = func() { s.annonces.Dire(annonces.Crowdsec, "") }
	if err := s.crowdsec.Ouvrir(ctx); err != nil {
		return echec(fmt.Errorf("crowdsec : %w", err))
	}
	s.mail = s.ouvrirMessagerie(cle, journal)
	ouverts = append(ouverts, s.mail.Fermer)
	if err := s.mail.Synchroniser(ctx); err != nil {
		return echec(fmt.Errorf("messagerie : %w", err))
	}
	dbRapports, err := base.Ouvrir(s.chemin("mail-rapports.db"))
	if err != nil {
		return echec(fmt.Errorf("base des rapports DMARC (mail-rapports.db) : %w", err))
	}
	ouverts = append(ouverts, dbRapports.Close)
	domainesLus := func() { s.annonces.Dire(annonces.Domaines, "") }
	s.dns = &dnspublic.Suivi{DB: s.db, Journal: journal.With("composant", "dns-public"), DNS: net.DefaultResolver,
		Adresses: func(ctx context.Context) ([]string, error) { return portsinternet.Lire(ctx, s.db) }, Messagerie: s.clesMail, Question: dnspublic.QuestionSysteme, Alias: dnspublic.AliasSysteme, Noms: s.nomsConnus,
		Serveurs: s.nomsServeursMail, Envoi: s.adressesEnvoi, Inverse: net.DefaultResolver.LookupAddr, Port: dnspublic.PortSysteme, ApresChange: domainesLus}
	s.domaines = &domaines.Suivi{DB: s.db, Journal: journal.With("composant", "domaines"),
		Sondes: func(ctx context.Context) ([]essais.Sonde, error) { return flotte.LireSondes(ctx, s.db) }, Autres: s.domainesPrincipaux, ApresChange: domainesLus}
	s.rapports = &rapportsmail.Suivi{DB: dbRapports, Reglages: s.db, Cle: cle, Journal: journal.With("composant", "rapports-mail"),
		Domaines: console.DomainesRapports(s.dns), Autres: s.mail.Rapports}
	if err := s.rapports.Ouvrir(ctx); err != nil {
		return echec(fmt.Errorf("rapports DMARC : %w", err))
	}
	s.certificats = &transparence.Suivi{DB: s.db, Client: cve.ClientHTTP(), Journal: journal.With("composant", "certificats-publics"), Domaines: s.domainesPrincipaux, ApresChange: domainesLus}
	s.malveillants = &malveillants.Liste{Dossier: cfg.Donnees, Client: cve.ClientHTTP(), Journal: journal.With("composant", "malveillants")}
	s.flux.Sortie = s.apresSortie
	if s.flux.SSH, err = fluxbloques.NouveauxEchecsSSH(ctx, s.dbFlux[0], journal.With("composant", "flux", "base", "ssh")); err != nil {
		return echec(fmt.Errorf("connexions SSH ratées : %w", err))
	}
	s.flux.SSH.Apres = func(adresse, machine string, le time.Time) {
		s.evenements.Noter(cyber.Evenement{Type: cyber.SSHRate, Machine: machine, Adresse: adresse, Dernier: le})
		s.attaques.Noter(attaques.Evenement{Genre: attaques.SSH, IP: adresse, Lieu: machine, Le: le})
	}
	// Plafonds d'après la taille du parc prévue (SPEC § 141).
	dims := config.DimensionsPour(config.TailleParcDefaut) // ajusté ensuite (parc.go)
	series := ingestion.LimitesSeriesDefaut()
	series.Total = dims.Series
	s.ing = ingestion.Nouvelle(ingestion.Options{DB: s.db, Metriques: s.met, Logs: s.jx, Journal: journal,
		Series: series, MaxSimultanees: dims.Places, MaxLegeres: dims.Legeres, MaxTelechargements: dims.Telechargements,
		RequetesIP: dims.RequetesIP, SondesDe: (&flotte.SondesCollecteurs{DB: s.db}).De,
		LogsRegardes: s.jx.Regarde,
		ApresLignes: func(ls []stockage.Ligne) {
			for _, l := range ls {
				s.motifs.Ajouter(l.Msg, l.T/1000)
			}
			s.flux.SSH.Lignes(ls)
			s.cyber.Lignes(ls, heuresure.Maintenant())
			s.logAlertes.Lignes(ls, heuresure.Maintenant())
		},
		// « Vérifier maintenant » (SPEC § 184) : le relevé demandé est
		// arrivé, les alertes sont réévaluées tout de suite.
		ApresMetriques: func(machine int64, t time.Time) {
			if flotte.MetriquesRecues(machine, t) { // conteneur arrêté ou lancé
				s.alertes.Reveiller()
				s.annonces.Dire(annonces.Conteneurs, "")
			}
			if s.revenues.noter(machine, t) {
				s.annonces.Dire(annonces.Machines, "")
			}
		},
		ApresSonde: s.sondeEssayee,
		Flux:       s.flux.Trier})
	magTrafic := &trafic.Magasin{DB: s.db}
	s.trafic = &trafic.Recepteur{Ingestion: s.ing, Magasin: magTrafic, Journal: journal.With("composant", "trafic")}
	hubDirect := direct.Nouveau() // direct des pages des machines (SPEC § 97)
	s.direct = hubDirect
	s.flotte = flotte.Nouvelle(flotte.Options{DB: s.db, Ingestion: s.ing, DossierVersions: s.chemin("versions"), Journal: journal, Cle: cle,
		Direct: hubDirect, ReveilAlertes: s.alertes.Reveiller, ApresSSH: s.apresSSH, ApresAttaquesWeb: s.apresAttaquesWeb,
		ApresPanne:   func(machine string) { s.annonces.Dire(annonces.Evenements, machine) },
		ApresDemande: func() { s.annonces.Dire(annonces.Machines, "") },
		// Topologie SNMP relevée seulement si le schéma réseau est actif
		// (SPEC § 214.5) ; la console est créée plus bas.
		Topologie: func() bool { return s.console != nil && s.console.SchemaActif() },
		// Pays des clients des classements horaires du trafic web (SPEC
		// § 219, lot 3) : seulement si la GeoIP est activée.
		Pays: func() func(netip.Addr) string {
			if s.console == nil || !s.console.GeoIPActive() {
				return nil
			}
			return s.geo.Pays
		},
		Fuseau: console.Fuseau})
	s.planif = &sauvegarde.Planificateur{Cle: cle, Version: version.Version, Journal: journal.With("composant", "sauvegarde"),
		ApresChange: func() { s.annonces.Dire(annonces.Taches, "") },
		Sources: sauvegarde.Sources{DB: s.db, Dossier: cfg.Donnees, FichierDemarrage: cfg.Fichier,
			Metriques: s.met, Logs: segmentsLogs{s.jx}}}
	s.redim = make(chan struct{}, 1)
	// Habitudes (SPEC § 190) : lues sur 14 jours, donc dans la base brute
	// et dans les agrégats (comme les courbes de l'interface).
	s.habitudes = &habitudes.Suivi{
		Lecteur: alertes.NouveauLecteur(storage.QueryableFunc(func(mint, maxt int64) (storage.Querier, error) {
			q, _, err := s.met.Interroger(mint, maxt)
			return q, err
		}), journal.With("composant", "habitudes")),
		Machines: s.machinesApprouvees, Fuseau: console.Fuseau, Journal: journal.With("composant", "habitudes")}
	detChangements := &changements.Detecteur{DB: s.db, Lecteur: alertes.Parc{L: alertes.NouveauLecteur(s.met.Requetes(), journal.With("composant", "changements"))},
		Journal: journal.With("composant", "changements")}
	s.cyber.Noter = detChangements.Signaler // comptes et droits (SPEC § 345)
	// Failles corrigées par les mises à jour de sécurité (OSV.dev, SPEC
	// § 248.7) : rien n'est demandé dehors tant que le réglage est décoché.
	suiviCVE := &cve.Suivi{DB: s.db, Lecteur: alertes.Parc{L: alertes.NouveauLecteur(s.met.Requetes(), journal.With("composant", "cve"))},
		Journal: journal.With("composant", "cve")}
	s.images = &imagesdocker.Suivi{DB: s.db, Lecteur: alertes.Parc{L: alertes.NouveauLecteur(s.met.Requetes(), journal.With("composant", "images-docker"))},
		Client: cve.ClientHTTP(), Journal: journal.With("composant", "images-docker")}
	if s.console, err = console.Nouvelle(ctx, console.Options{Gardien: s.gardien, Arrets: s.arrets, Annonces: s.annonces, Certificats: s.certificats, Images: s.images, CVEDemander: suiviCVE.Demander, Malveillants: s.malveillants, PortsInternet: s.ports, DNSPublic: s.dns, Domaines: s.domaines, Messagerie: s.mail, Pangolin: s.pangolin, Crowdsec: s.crowdsec, Attaques: s.attaques, Rapports: s.rapports, LogAlertes: s.logAlertes, Redimensionner: s.redimensionner, GeoIP: s.geo, Reseaux: s.reseaux, DB: s.db, Cle: cle, Journal: journal.With("composant", "console"),
		Version: version.Complete(), Debut: s.debut, Donnees: cfg.Donnees, Alertes: s.alertes, Aiguilleur: s.aiguille,
		Postier: s.postier, Metriques: s.met, Logs: s.jx, Ingestion: s.ing, Niveau: &NiveauJournal, Motifs: s.motifs, Direct: hubDirect,
		MajDemande: cfg.MajDemande, MajEtat: cfg.MajEtat, Flux: s.flux, Trafic: magTrafic, Habitudes: s.habitudes,
		TLSInterne: cfg.TLSActif(), TLS12Fichier: cfg.TLS12, OublierChangements: detChangements.Relire}); err != nil {
		return echec(fmt.Errorf("interface web : %w", err))
	}
	if err := s.console.ChargerAlertesLogs(ctx, 0); err != nil {
		return echec(fmt.Errorf("alertes sur les logs : %w", err))
	}
	suiviCVE.Active = s.console.CVEActive
	// Certificats du syslog des collecteurs (SPEC § 23.14) : démarche ACME
	// faite par le serveur, nom lu dans la configuration de chaque collecteur.
	gestCerts := &certsyslog.Gestionnaire{DB: s.db, Journal: journal.With("composant", "certificats"),
		Emetteur: &certsyslog.ACME{DB: s.db, Cle: cle, Journal: journal.With("composant", "certificats")},
		NomDe: func(ctx context.Context, machine int64) (string, error) {
			c, err := flotte.ConfigEffective(ctx, s.db, machine)
			if err != nil || c.Collecteur == nil || c.Collecteur.Syslog == nil {
				return "", err
			}
			return c.Collecteur.Syslog.NomCertificat, nil
		},
		Apres: flotte.SignalerConfig}
	// Arrêts (SPEC § 553) : noté juste avant les tâches de fond. Un démarrage
	// qui échoue ensuite (port pris…) est un arrêt propre, pas un plantage.
	if s.marche, s.arret, err = marche.Ouvrir(cfg.Donnees, version.Version, heuresure.Maintenant()); err != nil {
		journal.Warn("suivi des arrêts : fichier non écrit", "erreur", err)
	}
	ouverts = append(ouverts, func() error { return s.marche.Arreter(heuresure.Maintenant()) })
	interne := &interne{s: s}
	interne.executions.Apres = func(machine string) { s.annonces.Dire(annonces.Taches, machine) }
	fond, arret := context.WithCancel(context.Background())
	s.arretFond, s.finFond = arret, make(chan struct{})
	go func() {
		defer close(s.finFond)
		// Une erreur imprévue dans une tâche ne l'arrête plus qu'elle (SPEC
		// § 552) ; les essentielles, elles, font repartir tout le serveur.
		type tache struct {
			nom         string
			essentielle bool
			f           func(context.Context)
		}
		taches := []tache{
			{"alertes", true, s.alertes.Boucle}, {"regroupement des alertes", true, s.aiguille.Boucle}, {"envoi des messages", true, s.postier.Boucle},
			{"réception des données", true, s.ing.Boucle},
			{"machines", false, s.flotte.Boucle}, {"sauvegarde de Mirador", false, s.planif.Boucle}, {"mesures de Mirador", false, interne.boucle},
			{"interface", false, s.console.Boucle}, {"habitudes", false, s.habitudes.Boucle},
			{"bande passante", false, s.console.BoucleBandePassante}, // précalcul par heure de la page Bande passante
			{"sondes du serveur", false, (&sondeur{s: s}).boucle}, {"motifs des logs", false, s.motifs.Boucle},
			{"changements", false, detChangements.Boucle}, {"rangement des bases", false, s.boucleCompaction},
			{"HetrixTools", false, s.console.BoucleHetrix}, // sondes HetrixTools jamais bloquées (SPEC § 329)
			{"adresses de Mirador", false, s.console.BoucleAdressesMirador},
			{"hébergeurs des adresses", false, func(ctx context.Context) { s.reseaux.Boucle(ctx, s.console.ReseauxActifs) }},
			{"pays des adresses", false, func(ctx context.Context) { s.geo.Boucle(ctx, s.console.GeoIPActive) }},
			{"certificats des collecteurs", false, gestCerts.Tourner}, {"flux bloqués", false, s.flux.Boucle}, {"taille du parc", false, s.boucleParc},
			// Adresses IP (IPAM, SPEC § 158) : rien tant qu'il est désactivé.
			// Étape 2 : alerte « appareil inconnu » par le canal habituel.
			{"IPAM", false, (&ipam.Suivi{DB: s.db, Lecteur: alertes.Parc{L: alertes.NouveauLecteur(s.met.Requetes(), journal.With("composant", "ipam"))},
				Journal: journal.With("composant", "ipam"), Signaler: s.postier.Signaler, Langue: s.postier.Langue}).Boucle},
			// Expiration des noms de domaine (demande du 27/11).
			{"domaines", false, s.domaines.Boucle},
			{"certificats publics", false, func(ctx context.Context) { s.certificats.Boucle(ctx, s.console.CertificatsActifs) }},
			{"images Docker", false, func(ctx context.Context) { s.images.Boucle(ctx, s.console.ImagesActives) }},
			// Paquets en attente : « En attente depuis » (SPEC § 233).
			{"paquets en attente", false, (&paquets.Suivi{DB: s.db, Lecteur: alertes.Parc{L: alertes.NouveauLecteur(s.met.Requetes(), journal.With("composant", "paquets"))},
				Machines: s.machinesApprouveesErr, Journal: journal.With("composant", "paquets")}).Boucle},
			{"failles (CVE)", false, suiviCVE.Boucle},
			{"adresses malveillantes", false, func(ctx context.Context) { s.malveillants.Boucle(ctx, s.console.MalveillantsActif) }},
			{"ports vus d'Internet", false, s.ports.Boucle}, {"DNS public", false, s.dns.Boucle}, {"messagerie", false, s.mail.Boucle},
			{"tunnels Pangolin", false, s.pangolin.Boucle}, {"CrowdSec", false, s.crowdsec.Boucle}, {"rapports DMARC", false, s.rapports.Boucle},
			{"arrêts de Mirador", false, s.boucleMarche},
			// Bande passante : adresses trop longues reçues avant leur refus,
			// effacées une fois. En tâche de fond : le démarrage n'attend pas,
			// quel que soit leur nombre (mirador-maj-serveur remet l'ancienne
			// version si la nouvelle n'est pas prête en 3 min).
			{"nettoyage de la bande passante", false, func(ctx context.Context) {
				n, err := magTrafic.RetirerAdressesLongues(ctx)
				if n > 0 {
					journal.Info("bande passante : lignes à l'adresse trop longue retirées", "nombre", n)
				}
				if err != nil && ctx.Err() == nil {
					journal.Warn("bande passante : retrait des adresses trop longues", "erreur", err)
				}
			}}}
		fini := make(chan struct{}, len(taches))
		for _, x := range taches {
			go func() { s.gardien.Tourner(fond, x.nom, x.essentielle, x.f); fini <- struct{}{} }()
		}
		for range taches {
			<-fini
		}
	}()
	ouverts = append(ouverts, func() error { s.arreterFond(); return nil })

	s.web = web.Nouveau(web.Options{
		EcouteAgents:    cfg.EcouteAgents,
		EcouteInterface: cfg.EcouteInterface,
		TLSCertificat:   cfg.TLSCertificat,
		TLSCle:          cfg.TLSCle,
		TLSAuto:         cfg.TLSAuto,
		TLSAutoEmail:    cfg.TLSAutoEmail,
		TLSAutoAnnuaire: cfg.TLSAutoAnnuaire,
		TLSAutoCache:    filepath.Join(cfg.Donnees, "acme"),
		TLS12:           cfg.TLS12,
		TLS12Reglage:    s.console.TLS12Reglage,
		Proxys:          cfg.Proxys,
		AgentsEnDirect:  cfg.AgentsEnDirect,
		Journal:         journal,
		Agents:          s.routesAgents(),
		Interface:       s.routesInterface(),
	})
	if err := s.web.Demarrer(); err != nil {
		return echec(err)
	}
	ouverts = append(ouverts, func() error { s.web.Arreter(time.Second); return nil })
	if err := s.ouvrirAdmin(); err != nil {
		return echec(fmt.Errorf("socket d'administration : %w", err))
	}
	journal.Info("mirador-server démarré", "version", version.Complete(), "schema", v,
		"agents", cfg.EcouteAgents, "interface", cfg.EcouteInterface)
	noterPresence(cfg.MajDemande, journal)
	return s, nil
}

// noterPresence : « je tourne en version X » pour mirador-maj-serveur (SPEC
// § 102), une fois prêt à servir. Dossier absent (service non installé) :
// rien.
func noterPresence(dossier string, journal *slog.Logger) {
	if dossier == "" {
		return
	}
	if info, err := os.Stat(dossier); err != nil || !info.IsDir() {
		return
	}
	p := majserveur.Presence{Version: version.Version, DemarreLe: heuresure.Maintenant().Unix()}
	if err := majserveur.EcrireJSON(dossier, majserveur.NomPresence, p, 0o644); err != nil { // #nosec G306 -- lu par le service du VPS (root)
		journal.Warn("présence pour la mise à jour du serveur non écrite", "erreur", err)
	}
}

// Arreter ferme proprement, dans l'ordre : les écoutes (plus de nouvelles
// données), les tâches de fond, le stockage (bloc de logs en cours écrit),
// puis la base.
//
// Revue du 29/11 (S4) : Docker laisse 30 s (stop_grace_period du compose)
// avant SIGKILL. Les requêtes en cours sont annulées dès le début (les flux
// en direct ne retiennent plus l'arrêt) et le web n'a que 3 s : il reste le
// temps d'écrire le bloc de logs en cours (jx.Fermer).
func (s *Serveur) Arreter() {
	s.web.Arreter(delaiArretWeb)
	s.fermerAdmin()
	s.arreterFond()
	// Événements de sécurité de la dernière minute : plus rien n'en ajoute.
	fin, annuler := context.WithTimeout(context.Background(), 5*time.Second)
	s.evenements.Ecrire(fin, heuresure.Maintenant())
	annuler()
	if err := s.jx.Fermer(); err != nil {
		s.journal.Error("fermeture du stockage des logs", "erreur", err)
	}
	if err := s.met.Fermer(); err != nil {
		s.journal.Error("fermeture du stockage des métriques", "erreur", err)
	}
	if err := s.db.Close(); err != nil {
		s.journal.Error("fermeture de la base", "erreur", err)
	}
	for _, db := range s.dbFlux {
		if err := db.Close(); err != nil {
			s.journal.Error("fermeture d'une base des flux bloqués", "erreur", err)
		}
	}
	if err := errors.Join(s.mail.Fermer(), s.rapports.DB.Close()); err != nil {
		s.journal.Error("fermeture des bases de la messagerie", "erreur", err)
	}
	if err := s.crowdsec.DB.Close(); err != nil {
		s.journal.Error("fermeture de la base de CrowdSec", "erreur", err)
	}
	if err := s.marche.Arreter(heuresure.Maintenant()); err != nil {
		s.journal.Warn("suivi des arrêts", "erreur", err)
	}
}

// delaiArretWeb : temps laissé aux requêtes en cours à l'arrêt (déjà
// annulées : elles n'ont qu'à répondre). Les agents renvoient ce qui n'a
// pas été acquitté.
const delaiArretWeb = 3 * time.Second

// arreterFond arrête la boucle de l'ingestion (dernière écriture de vu_le).
func (s *Serveur) arreterFond() {
	s.arretFond()
	<-s.finFond
}

// routesAgents : API des agents (santé, métriques, logs, enrôlement,
// configuration, battement, mises à jour). Tout autre chemin : 501.
func (s *Serveur) routesAgents() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /sante", s.sante)
	s.ing.Routes(m)
	s.flotte.Routes(m)
	s.trafic.Routes(m)
	m.HandleFunc("/api/agent/blocklist/", s.console.ServirBlocage) // liste de blocage (SPEC § 324)
	m.HandleFunc("/api/agent/v1/", func(w http.ResponseWriter, _ *http.Request) {
		repondreJSON(w, http.StatusNotImplemented, map[string]string{"erreur": "pas encore disponible"})
	})
	return limiterCorps(m, 32<<20)
}

// routesInterface : interface web (étape 5) ; /sante reste hors session
// (healthcheck Docker et nginx).
func (s *Serveur) routesInterface() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /sante", s.sante)
	m.Handle("/", s.console)
	normal := limiterCorps(m, 1<<20)
	publication := limiterCorps(m, console.TailleMaxPublication+(1<<20))
	// Lots de rapports DMARC (SPEC § 381) et événements de Stalwart (§ 379).
	messagerie := limiterCorps(m, console.TailleMaxRapports)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Temps de calcul de l'interface (charge, retour du 26/11) : pas les
		// flux en direct (EventSource), qui attendent sans calculer.
		if !strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			defer charge.Noter(charge.Interface, time.Now())
		}
		// 1 Mio partout, sauf la publication d'une version de l'agent et les
		// lots de la messagerie.
		if r.URL.Path == "/updates/publish" {
			publication.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == "/mail/reports" || strings.HasPrefix(r.URL.Path, "/hook/messagerie/") {
			messagerie.ServeHTTP(w, r)
			return
		}
		normal.ServeHTTP(w, r)
	})
}

// sante : utilisé par Docker (healthcheck) et nginx. Ne donne aucune
// information sensible (ni version, ni chemins).
func (s *Serveur) sante(w http.ResponseWriter, r *http.Request) {
	ctx, annuler := context.WithTimeout(r.Context(), 2*time.Second)
	defer annuler()
	if err := s.db.PingContext(ctx); err != nil {
		repondreJSON(w, http.StatusServiceUnavailable, map[string]string{"etat": "base indisponible"})
		return
	}
	// Revue du 29/11 (S3) : le stockage n'écrit plus (disque plein…).
	if raison := s.panneStockage(heuresure.Maintenant()); raison != "" {
		repondreJSON(w, http.StatusServiceUnavailable, map[string]string{"etat": raison})
		return
	}
	repondreJSON(w, http.StatusOK, map[string]string{"etat": "ok"})
}

// delaiPanneStockage : écritures sur disque en échec sans interruption
// depuis plus longtemps : /sante répond 503 et le heartbeat est suspendu
// (revue du 29/11, S3). Un serveur qui ne reçoit rien n'écrit rien, donc
// n'échoue pas : il n'est pas déclaré en panne.
const delaiPanneStockage = 3 * time.Minute

// panneStockage : raison de la panne d'écriture des métriques ou des logs
// à l'instant t ("" si tout va bien). Texte court, sans chemin ni détail
// interne (lu par /sante, sans session).
func (s *Serveur) panneStockage(t time.Time) string {
	var raisons []string
	for _, b := range []struct {
		nom   string
		sante *stockage.Sante
	}{{"métriques", &s.met.Sante}, {"logs", &s.jx.Sante}} {
		if panne, depuis := b.sante.EnPanne(t, delaiPanneStockage); panne {
			raisons = append(raisons, fmt.Sprintf("écriture des %s en échec depuis %s", b.nom, durees.Texte(t.Sub(depuis))))
		}
	}
	return strings.Join(raisons, " ; ")
}

// limiterCorps borne la taille des requêtes (protection mémoire).
func limiterCorps(h http.Handler, max int64) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, max)
		h.ServeHTTP(w, r)
	})
}

func repondreJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// segmentsLogs adapte le moteur de logs au paquet sauvegarde.
type segmentsLogs struct{ m *journaux.Moteur }

func (a segmentsLogs) Segments() ([]sauvegarde.Segment, func(), error) {
	segs, liberer, err := a.m.Segments()
	if err != nil {
		return nil, liberer, err
	}
	out := make([]sauvegarde.Segment, len(segs))
	for i, x := range segs {
		out[i] = sauvegarde.Segment{Nom: x.Nom, Chemin: x.Chemin, Taille: x.Taille, Contenu: x.Contenu}
	}
	return out, liberer, nil
}
