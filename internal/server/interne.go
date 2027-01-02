// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"fmt"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/charge"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/certsyslog"
	"mirador-stack/internal/server/changements"
	"mirador-stack/internal/server/console"
	"mirador-stack/internal/server/cve"
	"mirador-stack/internal/server/cyber"
	"mirador-stack/internal/server/domaines"
	"mirador-stack/internal/server/entrants"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/heuresure"
	"mirador-stack/internal/server/ipam"
	"mirador-stack/internal/server/modeles"
	"mirador-stack/internal/server/notif"
	"mirador-stack/internal/server/sauvegarde"
	"mirador-stack/internal/server/servicesmetier"
	"mirador-stack/internal/server/stockage"
	"mirador-stack/internal/server/taches"
)

// Métriques internes (supervision de la supervision, SPEC.md § 17.3).
//
// Chaque minute, le serveur écrit quelques séries sur lui-même dans sa propre
// base, sous instance="mirador-server", job="mirador". Les règles mirador
// (alertes.ReglesMirador) les lisent comme n'importe quelle métrique, et
// l'interface pourra les afficher. Coût : quelques dizaines de séries.

// InstanceServeur : étiquette instance des métriques internes.
const InstanceServeur = "mirador-server"

// Historiques de la base (alertes résolues, envois, audit) : durées réglées
// dans « Conservation des données » (SPEC § 18.16), purge une fois par jour.

type interne struct {
	s          *Serveur
	cumulAvant time.Duration
	purgeeLe   time.Time
	mesureeLe  time.Time
	lecteur    *alertes.Lecteur // états des services (SPEC § 50)
	executions taches.Noteur    // historique des tâches (SPEC § 95)
	// Derniers relevés lus des tâches suivies, gardés pour un tour où la
	// lecture échoue.
	relevesSuivies map[string]*taches.Detectee
	etatsApps      map[string]int // dernier état écrit de chaque application
	dmarc          echecsDMARC    // rapports DMARC (SPEC § 381)
}

// delaiServicesAttendus : sans donnée reçue d'une machine depuis ce temps,
// ses « services attendus » ne sont plus écrits. Plus court que le « pour »
// de la règle (15 min) : la série disparaît avant que l'alerte ne parte.
const delaiServicesAttendus = 3 * time.Minute

// maxSeriesCyber : séries de comptes, droits et fichiers au plus (SPEC § 345).
const maxSeriesCyber = 200

// maxSeriesMachine : pour une seule machine, et un seul type.
const maxSeriesMachine = 40

func (i *interne) boucle(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		i.tour(ctx, heuresure.Maintenant())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// tour écrit les métriques internes de l'instant t.
func (i *interne) tour(ctx context.Context, t time.Time) {
	defer charge.Noter(charge.Fond, time.Now())
	s := i.s
	if i.lecteur == nil {
		i.lecteur = alertes.NouveauLecteur(s.met.Requetes(), s.journal.With("composant", "services"))
	}
	ms := t.UnixMilli()
	var series []stockage.Serie
	ajout := func(nom string, v float64, etq ...string) {
		ls := []stockage.Label{{Nom: "__name__", Valeur: nom}, {Nom: "instance", Valeur: InstanceServeur}, {Nom: "job", Valeur: "mirador"}}
		for k := 0; k+1 < len(etq); k += 2 {
			if etq[k] == "instance" { // série qui concerne une machine
				ls[1].Valeur = etq[k+1]
				continue
			}
			ls = append(ls, stockage.Label{Nom: etq[k], Valeur: etq[k+1]})
		}
		serie := stockage.Serie{Points: []stockage.Point{{T: ms, V: v}}}
		for _, l := range ls {
			serie.Remplacer(l.Nom, l.Valeur)
		}
		series = append(series, serie)
	}

	// Sauvegardes : dernière réussite (à défaut, le démarrage du serveur :
	// l'alerte part si aucune sauvegarde n'a réussi 26 h après) et dernier échec.
	if ok, trouve, err := sauvegarde.DerniereReussie(ctx, s.db); err == nil {
		quand := s.debut
		if trouve {
			quand = time.Unix(ok.Fin, 0)
		}
		ajout("mirador_sauvegarde_derniere_reussie_timestamp_seconds", float64(quand.Unix()))
	}
	if h, err := sauvegarde.Historique(ctx, s.db, 5); err == nil {
		echec := 0.0
		for _, e := range h { // la plus récente terminée
			if e.Statut == "ok" {
				break
			}
			if e.Statut == "echec" {
				echec = 1
				break
			}
		}
		ajout("mirador_sauvegarde_derniere_en_echec", echec)
	}
	if r, ok, err := sauvegarde.LireRelecture(ctx, s.db); err == nil && ok {
		abimee := 0.0
		if r.Erreur != "" {
			abimee = 1
		}
		ajout("mirador_sauvegarde_illisible", abimee)
	}
	// Copies distantes (SPEC § 532) : pas encore relue ou pas lisible par sa
	// clé, une destination n'a pas de mesure.
	if l, err := sauvegarde.LireRelecturesDistantes(ctx, s.db); err == nil {
		for nom, r := range l {
			if r.Le == 0 {
				continue
			}
			abimee := 0.0
			if r.Erreur != "" {
				abimee = 1
			}
			ajout("mirador_sauvegarde_copie_illisible", abimee, "destination", nom)
		}
	}

	// VM et conteneurs Proxmox exclus de la règle VMSansSauvegarde (retour
	// du 25/11) : une série par invité exclu, que la règle écarte.
	if l, err := alertes.LireInvitesExclus(ctx, s.db); err == nil {
		for _, e := range l {
			ajout(alertes.MetriqueInviteExclue, 1, "instance", e.Machine, "id", e.ID)
		}
	}

	// Serveurs DHCP confirmés, que la règle DhcpServeurInconnu écarte (SPEC § 409).
	if l, err := ipam.LireDHCPConnus(ctx, s.db); err == nil {
		for _, x := range l {
			ajout(alertes.MetriqueDHCPConnu, 1, "collecteur", x.Collecteur, "serveur", x.Serveur)
		}
	}

	// Expiration des noms de domaine (demande du 27/11).
	if ds, err := domaines.Lister(ctx, s.db); err == nil {
		for _, d := range ds {
			if !d.Expire.IsZero() {
				ajout(domaines.Metrique, float64(d.Expire.Unix()), "domaine", d.Nom)
			}
			for _, c := range d.Registre.Recents() {
				if t.Sub(time.Unix(c.Le, 0)) < gardeFait {
					ajout(domaines.MetriqueRegistre, 1, "domaine", d.Nom, "quoi", c.Quoi)
				}
			}
		}
	}

	// Échéances écrites à la main, du jour du rappel à une semaine après la
	// date (SPEC § 500).
	for _, e := range console.EcheancesARappeler(ctx, s.db, t) {
		ajout(flotte.MetriqueEcheance, float64(e.Jours), "nom", e.Nom, "genre", e.Genre)
	}

	// Connexions SSH depuis une adresse nouvelle (demande du 27/11) : une
	// série par adresse, tenue 24 h ou jusqu'à « C'est moi ».
	if l, err := flotte.SSHNouvelles(ctx, s.db, t); err == nil {
		for _, c := range l {
			ajout(flotte.MetriqueSSHNeuve, 1, "instance", c.Machine, "adresse", c.Adresse, "utilisateur", c.Utilisateur)
		}
	}

	// Connexion SSH réussie depuis une adresse qui en a raté beaucoup
	// aujourd'hui ou hier (SPEC § 343).
	if l, err := flotte.SSHReussies(ctx, s.db, t); err == nil && s.flux != nil && s.flux.SSH != nil {
		for _, c := range l {
			if n, err := s.flux.SSH.Echecs(ctx, t.Add(-24*time.Hour), c.Adresse); err == nil && n > 0 {
				ajout(flotte.MetriqueSSHForcee, float64(n), "instance", c.Machine, "adresse", c.Adresse, "utilisateur", c.Utilisateur)
			}
		}
	}

	// Failles déjà exploitées qu'une mise à jour en attente corrige (SPEC § 344).
	if par, err := cve.ParMachine(ctx, s.db); err == nil {
		for m, n := range par {
			ajout(cve.MetriqueExploitee, float64(n), "instance", m)
		}
	}

	// Comptes, droits et fichiers sensibles changés depuis moins de 24 h et pas
	// reconnus (« C'est moi », SPEC § 606), et commandes sudo refusées dans l'heure (SPEC § 345 et 346).
	// Une place par type et par machine : cent fichiers changés sur un site ne
	// doivent pas cacher un nouveau fichier SUID, ni ce qui arrive ailleurs.
	for _, typ := range changements.Cyber {
		if l, err := changements.AAlerter(ctx, s.db, typ, t, 10*maxSeriesCyber); err == nil {
			total, par := 0, map[string]int{}
			for _, c := range l {
				if par[c.Machine]++; par[c.Machine] <= maxSeriesMachine && total < maxSeriesCyber {
					total++
					ajout(cyber.MetriqueChangement, 1, "instance", c.Machine, "type", c.Type, "detail", c.Detail)
				}
			}
		}
	}
	for i, r := range s.cyber.Refus(t) {
		motif := "mot_de_passe"
		if r.Interdit {
			motif = "interdit"
		}
		if i < maxSeriesCyber {
			ajout(cyber.MetriqueSudo, float64(r.N), "instance", r.Machine, "utilisateur", r.Compte, "motif", motif)
		}
	}

	// Événements de sécurité, suites suspectes, alertes sur les logs (SPEC
	// § 352 à 360).
	s.ajoutsCyber(ctx, t, ajout)
	s.ajoutsPortsInternet(ctx, t, ajout)
	s.ajoutsTraces(ctx, func(expr string) ([]alertes.Echantillon, error) { return i.lecteur.InstantParc(ctx, expr, t) }, ajout)
	i.ajoutsMail(ctx, t, ajout)
	if s := i.s.pangolin; s != nil {
		s.Series(ajout)
	}
	if s := i.s.crowdsec; s != nil {
		s.Series(ajout)
	}

	// Machines : décalage d'horloge, mise à jour en échec.
	var noms []string                // noms du parc (machine des alertes reçues par webhook)
	var enregistrees map[string]bool // nil : liste illisible (applications, SPEC § 573)
	if ms, err := flotte.ListerMachines(ctx, s.db); err == nil {
		enregistrees = make(map[string]bool, len(ms))
		for _, m := range ms {
			enregistrees[m.Nom] = true
		}
		s.vus.remplacer(ms)                                             // vu_le relu chaque minute (SPEC § 46)
		releves, _ := flotte.RelevesParCollecteur(ctx, s.db)            // équipements (nom → collecteur)
		arrets, _ := flotte.ArretsRecents(ctx, s.db, t.Add(-time.Hour)) // SPEC § 559
		for _, m := range ms {
			if m.Statut != "approuvee" {
				continue
			}
			noms = append(noms, m.Nom)
			if n := arrets[m.ID]; n > 0 { // rien sur une machine sans problème
				ajout("mirador_machine_agent_arrets_heure", float64(n), "instance", m.Nom, "programme", programmeDe(m.Type))
			}
			// Dernières métriques reçues (règle AgentMuet au-delà de 24 h,
			// SPEC § 45). Avant toute réception depuis le démarrage : vu_le
			// (dernière requête, enregistrée en base). Pas pour les
			// équipements relevés par un collecteur : ils n'ont pas
			// node_uname_info, AgentMuet ne les concerne pas.
			if _, equipement := releves[m.Nom]; !equipement {
				recue, ok := s.ing.DerniereReception(m.ID)
				if !ok {
					recue = m.VuLe
				}
				if recue > 0 {
					ajout(alertes.MetriqueDerniereReception, float64(recue), "instance", m.Nom)
				}
			}
			if d, ok := s.ing.Decalage(m.ID); ok {
				ajout("mirador_machine_decalage_horloge_secondes", d.Seconds(), "instance", m.Nom)
			}
			// Mesures écartées par l'ingestion (revue du 29/11, A4) : datées
			// dans le futur (horloge en avance) ou de plus de 24 h. Rien
			// pour une machine qui n'en a jamais eu (pas de série vide).
			if futurs, anciens := s.ing.PointsEcartes(m.ID); futurs+anciens > 0 {
				ajout("mirador_machine_points_ecartes_total", float64(futurs), "instance", m.Nom, "raison", "futur")
				ajout("mirador_machine_points_ecartes_total", float64(anciens), "instance", m.Nom, "raison", "ancien")
			}
			if m.MajEchec != "" {
				ajout("mirador_machine_maj_echec", 1, "instance", m.Nom, "version", m.MajEchec)
			}
			// Certificat du syslog d'un collecteur (SPEC § 23.14) : échéance et
			// dernier essai en échec (règles CertificatSyslog…).
			if m.Type == "collecteur" {
				if e, err := certsyslog.LireEtat(ctx, s.db, m.ID); err == nil && e.CSR {
					if e.Fin > 0 {
						ajout("mirador_collecteur_certificat_fin_timestamp_seconds", float64(e.Fin), "instance", m.Nom)
						_, signaler, _ := certsyslog.Delais(e.Certificat)
						ajout("mirador_collecteur_certificat_alerte_secondes", signaler.Seconds(), "instance", m.Nom)
					}
					echec := 0.0
					if e.Erreur != "" {
						echec = 1
					}
					ajout("mirador_collecteur_certificat_echec", echec, "instance", m.Nom)
				}
			}
			// Modèles de surveillance (SPEC § 24.2) : seuil effectif de chaque
			// paramètre (les règles des modèles s'y comparent) et règles
			// importées remplacées pour cette machine.
			if effs, err := modeles.Effectifs(ctx, s.db, m.ID, m.Groupe); err == nil {
				for _, e := range effs {
					ajout("mirador_machine_modele", 1, "instance", m.Nom, "modele", e.Modele.Nom)
					for p, v := range e.Parametres {
						ajout(alertes.SerieSeuilModele, v, "instance", m.Nom, "modele", e.Modele.Nom, "parametre", p)
					}
					for _, r := range e.Modele.Regles {
						if r.Remplace != "" {
							ajout("mirador_machine_regle_remplacee", 1, "instance", m.Nom, "regle", r.Remplace)
						}
					}
					// Services attendus : seulement si la machine répond. Une
					// machine muette n'envoie plus l'état de ses services ;
					// sans cela, la règle ServiceDuModeleAbsent les croyait
					// tous désinstallés et ajoutait une alerte par service à
					// côté d'AgentMuet (retour du 16/11, SPEC § 34.6).
					if t.Sub(time.Unix(m.VuLe, 0)) > delaiServicesAttendus {
						continue
					}
					for _, svc := range e.Services {
						ajout("mirador_modele_service", 1, "instance", m.Nom, "modele", e.Modele.Nom, "name", svc)
					}
				}
			}
		}
	}

	// Services (SPEC § 50) : état de chaque service (0 OK, 1 dégradé,
	// 2 en panne), lu par les règles ApplicationEnPanne et ApplicationDegradee (§ 65).
	if svcs, err := servicesmetier.Lire(ctx, s.db); err == nil && len(svcs) > 0 && s.alertes != nil {
		r, _ := notif.LireReglages(ctx, s.db)
		sondes, _ := flotte.LireSondes(ctx, s.db) // erreur : toutes les séries comptent
		etats := map[string]int{}
		for _, e := range servicesmetier.Calculer(ctx, i.lecteur, s.alertes.EnCours(), r.ReglesPanne, sondes, enregistrees, svcs, t) {
			// Lecture en échec : le dernier état connu est gardé (SPEC § 307) ;
			// rien d'écrit s'il n'y en a pas (serveur qui vient de démarrer).
			dernier, connu := i.etatsApps[e.Nom]
			if e.Incertain != servicesmetier.OK && !connu {
				continue
			}
			etat := e.AvecDernier(dernier)
			etats[e.Nom] = etat
			ajout("mirador_service_etat", float64(etat), "service", e.Nom)
		}
		i.etatsApps = etats
	}

	// Tâches planifiées suivies (SPEC § 80) : échéance de chacune (règle
	// TacheEnRetard) et, pour les tâches « ping », leur dernier signal
	// (règle TacheEnEchec).
	// Historique (SPEC § 95) : chaque nouvelle exécution est notée, suivie ou
	// non (l'historique est déjà là le jour où on la suit) ; les anomalies
	// (durée, taille) des tâches suivies sont écrites pour la règle TacheAnormale.
	if ts, err := taches.Lister(ctx, s.db); err == nil {
		det, errLecture := taches.Detectees(func(expr string) ([]alertes.Echantillon, error) { return i.lecteur.InstantParc(ctx, expr, t) })
		suivies := i.relevesSuivies
		if errLecture != nil {
			// Lecture en échec : pas prise pour « aucune tâche ». Les tâches
			// suivies gardent leur dernier relevé lu (échéance et retard
			// restent), et aucune exécution n'est notée (det est vide).
			s.journal.Warn("relevés des tâches illisibles : derniers relevés gardés", "err", errLecture)
		} else {
			suivies = map[string]*taches.Detectee{}
			for _, x := range ts {
				if d := det[x.Cle]; d != nil {
					suivies[x.Cle] = d
				}
			}
			i.relevesSuivies = suivies
		}
		ts = taches.AvecReleves(ts, suivies)
		suivie := map[string]bool{}
		for _, x := range ts {
			suivie[x.Cle] = true
		}
		for k, d := range det {
			if err := i.executions.NoterDe(ctx, s.db, k, d.Releve, d.Emetteur, func(cle string) bool { return suivie[cle] }); err != nil {
				s.journal.Warn("historique des tâches", "err", err)
				break
			}
		}
		// Sans relevé en ce moment : dernière exécution connue (SPEC § 274).
		if ts, err = taches.AvecDernieres(ctx, s.db, ts); err != nil {
			s.journal.Warn("historique des tâches", "err", err)
		}
		cles := make([]string, 0, len(ts))
		for _, x := range ts {
			if x.Source == taches.SourcePing {
				_ = i.executions.Noter(ctx, s.db, x.Cle, x.Releve)
			}
			cles = append(cles, x.Cle)
		}
		anomalies := map[string][]taches.Anomalie{}
		if hist, err := taches.Historiques(ctx, s.db, cles, 30); err == nil {
			for _, x := range ts {
				if a := taches.Anomalies(x.Releve, hist[x.Cle], t); len(a) > 0 {
					anomalies[x.Cle] = a
				}
			}
		}
		for _, se := range taches.Series(ts, anomalies, taches.LireMots(ctx, s.db)) {
			ajout(se.Nom, se.Valeur, se.Etiquettes...)
		}
	}

	// Habitudes (SPEC § 190) : valeur des 15 dernières minutes et limites de
	// l'heure en cours, par machine et par mesure (règles Inhabituel et
	// InhabituelBas). Rien tant que l'habitude n'est pas connue (~5 jours).
	if s.habitudes != nil {
		for _, e := range s.habitudes.Etats(t) {
			ajout("mirador_habitude_valeur", e.Valeur, "instance", e.Instance, "mesure", e.Mesure)
			ajout("mirador_habitude_haut", e.Haut, "instance", e.Instance, "mesure", e.Mesure)
			if e.AvecBas {
				ajout("mirador_habitude_bas", e.Bas, "instance", e.Instance, "mesure", e.Mesure)
			}
		}
	}

	// Liste de blocage (SPEC § 326) : machines qui ne la lisent plus.
	if s.console != nil {
		for nom, retard := range s.console.RetardsBlocage(ctx, t) {
			v := 0.0
			if retard {
				v = 1
			}
			ajout("mirador_blocage_lecture_retard", v, "lecteur", nom)
		}
	}

	// Webhooks entrants (SPEC § 256) : fin automatique des alertes que
	// l'outil ne termine pas, puis une série par alerte (aussi écrite à la
	// réception, par la console : ici, elle reste à jour).
	if _, err := entrants.Nettoyer(ctx, s.db, t); err != nil {
		s.journal.Warn("webhooks entrants", "err", err)
	}
	if l, err := entrants.Alertes(ctx, s.db, noms); err == nil {
		series = append(series, entrants.Series(l, t)...)
	}

	// Étiquettes libres (SPEC § 59) : une série par étiquette, pour les
	// règles (« and on (instance) mirador_element_etiquette{cle="critique", valeur="oui"} »).
	var brutEtq string
	if s.db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = 'etiquettes_elements'`).Scan(&brutEtq) == nil {
		var etq map[string]map[string]string
		if json.Unmarshal([]byte(brutEtq), &etq) == nil {
			for el, kv := range etq {
				for k, v := range kv {
					if nom, ok := strings.CutPrefix(el, "m:"); ok {
						ajout("mirador_element_etiquette", 1, "instance", nom, "cle", k, "valeur", v)
					} else {
						ajout("mirador_element_etiquette", 1, "element", el, "cle", k, "valeur", v)
					}
				}
			}
		}
	}

	// Motifs de logs gardés par le registre (SPEC § 52, 5 000 au plus).
	if s.motifs != nil {
		ajout("mirador_logs_motifs", float64(s.motifs.Nombre()))
	}

	// Volume des logs : lignes reçues par hôte (compteur depuis le démarrage).
	for h, n := range s.ing.LignesParHote() {
		if h != "" {
			ajout("mirador_logs_recues_total", float64(n), "instance", h)
		}
	}

	// Disque des données, taille des bases.
	var st syscall.Statfs_t
	if err := syscall.Statfs(s.cfg.Donnees, &st); err == nil {
		ajout("mirador_disque_libre_octets", float64(st.Bavail)*float64(st.Bsize))
		ajout("mirador_disque_total_octets", float64(st.Blocks)*float64(st.Bsize))
	}
	if fi, err := os.Stat(s.chemin("mirador.db")); err == nil {
		ajout("mirador_base_octets", float64(fi.Size()))
	}
	if t.Sub(i.mesureeLe) >= 10*time.Minute { // parcours des dossiers : rarement
		i.mesureeLe = t
		brut, agrege := s.met.Taille()
		ajout("mirador_metriques_octets", float64(brut), "base", "brut")
		ajout("mirador_metriques_octets", float64(agrege), "base", "agrege")
	}

	// Processus et moteur d'alertes.
	rssTotal, anon := memoireProcessus()
	ajout("mirador_processus_rss_octets", float64(rssTotal))
	// Mémoire propre du programme (retour du 26/11 : la RSS compte aussi le
	// cache des fichiers de la base de mesures, que le noyau reprend).
	ajout("mirador_processus_anon_octets", float64(anon))
	// Temps de calcul (charge) : CPU réel, ramasse-miettes, temps par partie.
	ajout("mirador_serveur_cpu_secondes_total", charge.CPUProcessus().Seconds())
	ajout("mirador_serveur_cpu_gc_secondes_total", charge.CPUGC().Seconds())
	// Ramasse-miettes (SPEC § 237) : mémoire vivante, marge avant le
	// prochain nettoyage, plafond, nombre de passages et mémoire allouée.
	g := charge.LireMemoireGo()
	ajout("mirador_go_tas_vivant_octets", float64(g.Vivant))
	ajout("mirador_go_tas_objectif_octets", float64(g.Objectif))
	ajout("mirador_go_plafond_octets", float64(g.Plafond))
	ajout("mirador_go_gogc_pourcent", float64(g.GOGC))
	ajout("mirador_go_nettoyages_total", float64(g.Passages))
	ajout("mirador_go_alloue_octets_total", g.Alloue)
	// Limite du conteneur (SPEC § 239) : la page Santé avertit si
	// GOMEMLIMIT laisse trop peu de place sous elle.
	if l := charge.LimiteConteneur(); l > 0 {
		ajout("mirador_go_limite_conteneur_octets", float64(l))
	}
	// Mémoire du conteneur (SPEC § 335) : part que le noyau peut reprendre,
	// fichiers relus du disque faute de place.
	if m, ok := charge.LireMemoireConteneur(); ok {
		ajout("mirador_conteneur_memoire_octets", float64(m.Utilisee))
		ajout("mirador_conteneur_memoire_fichiers_octets", float64(m.Fichiers))
		ajout("mirador_conteneur_relectures_octets_total", float64(m.Relectures))
	}
	for p, nom := range charge.Noms {
		ajout("mirador_serveur_temps_secondes_total", charge.Cumul(charge.Partie(p)).Seconds(), "partie", nom)
	}
	if s.alertes != nil {
		ajout("mirador_serveur_temps_secondes_total", s.alertes.DureeCumulee().Seconds(), "partie", "alertes")
	}
	ajout("mirador_points_recus_total", float64(s.met.Points.Load()))
	ajout("mirador_points_rejetes_total", float64(s.met.Rejetes.Load()))
	// Le serveur écrit-il encore ? (revue du 29/11, S3). Ces séries partent
	// dans la base qui peut justement être en panne : /sante et le
	// heartbeat préviennent sans elles ; ici, l'historique après coup.
	ajout("mirador_ecritures_echec_total", float64(s.met.Sante.Echecs.Load()), "base", "metriques")
	ajout("mirador_ecritures_echec_total", float64(s.jx.Sante.Echecs.Load()), "base", "logs")
	ajout("mirador_ingestion_refus_503_total", float64(s.ing.Compteurs.Refus503.Load()))
	ajout("mirador_logs_blocs_abimes_total", float64(s.jx.BlocsAbimes.Load()))
	ajout("mirador_logs_lignes_perdues_total", float64(s.jx.LignesPerdues.Load()))
	if s.alertes != nil {
		cumul := s.alertes.DureeCumulee()
		ajout("mirador_alertes_duree_cycle_secondes", (cumul - i.cumulAvant).Seconds())
		i.cumulAvant = cumul
		par := map[string]int{alertes.Critique: 0, alertes.Avertissement: 0, alertes.Info: 0}
		for _, a := range s.alertes.EnCours() {
			if a.Etat == alertes.Active {
				par[a.Gravite]++
			}
		}
		for g, n := range par {
			ajout("mirador_alertes_actives", float64(n), "severity", g)
		}
		erreurs := 0
		for _, r := range s.alertes.Sante() {
			if r.Erreur != "" {
				erreurs++
			}
		}
		ajout("mirador_regles_en_erreur", float64(erreurs))
	}

	if s.postier != nil {
		canaux, hbOK, _ := s.postier.Etat()
		for _, c := range canaux {
			panne := 0.0
			if c.EnPanne {
				panne = 1
			}
			ajout("mirador_canal_en_panne", panne, "canal", c.Nom, "role", c.Role)
		}
		ajout("mirador_file_notifications", float64(s.postier.TailleFile(ctx)))
		if !hbOK.IsZero() {
			ajout("mirador_heartbeat_dernier_ok_timestamp_seconds", float64(hbOK.Unix()))
		}
	}

	if err := s.met.Ecrire(ctx, series); err != nil {
		s.journal.Error("métriques internes", "erreur", err)
	}

	if t.Sub(i.purgeeLe) >= 24*time.Hour && heuresure.PurgePermise() {
		cons, err := console.LireConservation(ctx, s.db)
		if err != nil { // pas de purge avec les durées par défaut : relu à la minute suivante (SPEC § 612)
			s.journal.Error("conservation illisible : purge du jour remise", "erreur", err)
			return
		}
		i.purgeeLe = t
		hist := time.Duration(cons.Historique)
		if _, err := notif.PurgerEnvois(ctx, s.db, t.Add(-hist)); err != nil {
			s.journal.Error("purge de l'historique des envois", "erreur", err)
		}
		if n, err := alertes.PurgerHistorique(ctx, s.db, t.Add(-hist)); err != nil {
			s.journal.Error("purge de l'historique des alertes", "erreur", err)
		} else if n > 0 {
			s.journal.Info("historique des alertes purgé", "lignes", n)
		}
		donnees := max(time.Duration(cons.Brut), time.Duration(cons.Agrege), time.Duration(cons.Logs))
		if n, err := purgerTables(ctx, s.db, t, hist, donnees); err != nil {
			s.journal.Error("purge des tables anciennes", "erreur", err)
		} else if n > 0 {
			s.journal.Info("tables anciennes purgées", "lignes", n)
		}
		if err := cyber.Purger(ctx, s.db, t); err != nil {
			s.journal.Error("purge des événements de sécurité", "erreur", err)
		}
		if n, err := console.PurgerAudit(ctx, s.db, t.Add(-time.Duration(cons.Audit))); err != nil {
			s.journal.Error("purge du journal d'audit", "erreur", err)
		} else if n > 0 {
			s.journal.Info("journal d'audit purgé", "lignes", n, "conservation", cons.Audit.String())
			_ = console.Auditer(ctx, s.db, "tâche de fond", "audit_purge", "audit", "", fmt.Sprintf("%d lignes de plus de %s", n, cons.Audit), "", t)
		}
	}
}

// rss : mémoire résidente du processus (octets), lue dans /proc/self/status.
func rss() int64 {
	r, _ := memoireProcessus()
	return r
}

// memoireProcessus : RSS totale et part anonyme (mémoire propre, sans le
// cache des fichiers projetés), en octets.
func memoireProcessus() (total, anon int64) {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0, 0
	}
	lire := func(v string) int64 {
		n, _ := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64)
		return n * 1024
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "VmRSS:"); ok {
			total = lire(v)
		} else if v, ok := strings.CutPrefix(l, "RssAnon:"); ok {
			anon = lire(v)
		}
	}
	return total, anon
}

// programmeDe : programme installé sur une machine de ce type.
func programmeDe(genre string) string {
	if genre == "collecteur" {
		return protocole.ProduitCollecteur
	}
	return protocole.ProduitAgent
}
