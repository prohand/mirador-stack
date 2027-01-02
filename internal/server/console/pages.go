// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/majagent"
	"mirador-stack/internal/gardien"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/ingestion"
	"mirador-stack/internal/server/notif"
	"mirador-stack/internal/server/sauvegarde"
	"mirador-stack/internal/server/servicesmetier"
	"mirador-stack/internal/signature"
	essais "mirador-stack/internal/sondes"
)

// routesPages : pages de supervision et de réglage.
func (c *Console) routesPages() {
	m := c.mux
	m.HandleFunc("GET /fragments/home", c.lecture(c.fragmentAccueil))
	m.HandleFunc("GET "+cheminVivant, c.limite(c.fluxVivant)) // SPEC § 524
	m.HandleFunc("GET /wall", c.lecture(c.pageMur))
	m.HandleFunc("GET /machines", c.limite(c.pageMachines))
	m.HandleFunc("GET /containers", c.lecture(c.pageConteneurs))
	m.HandleFunc("GET "+cheminConteneursDirect, c.lecture(c.fluxConteneurs)) // SPEC § 526
	m.HandleFunc("GET /probes", c.lecture(c.pageSondes))
	m.HandleFunc("GET /domains", c.lecture(c.pageDomaines)) // Domaines (SPEC § 393)
	m.HandleFunc("POST /domains", c.admin(c.postDomaines))
	m.HandleFunc("GET /domains/{nom}", c.lecture(c.pageDomaine)) // fiche (SPEC § 470)
	m.HandleFunc("POST /domains/{nom}", c.admin(c.postDomaineNote))
	m.HandleFunc("GET /cybersecurity", c.admin(c.pageCyber)) // Cybersécurité (SPEC § 348)
	m.HandleFunc("POST /cybersecurity", c.admin(c.postCyber))
	m.HandleFunc("GET /cybersecurity/live", c.admin(c.pageAttaquesDirect)) // grand écran (SPEC § 510)
	m.HandleFunc("GET /cybersecurity/live/stream", c.admin(c.attaquesDirect))
	m.HandleFunc("GET /mail", c.admin(c.pageMail)) // Messagerie (SPEC § 375 et 379)
	m.HandleFunc("GET /mail/message/{id}", c.admin(c.pageMessage))
	m.HandleFunc("GET "+cheminListeMail, c.admin(c.fragmentMail)) // la page ouverte s'actualise (SPEC § 412)
	m.HandleFunc("GET /data/mail", c.admin(c.donneesCourbeMail))
	m.HandleFunc("GET /mail.csv", c.admin(c.csvMail))
	m.HandleFunc("POST /mail", c.admin(c.postMail))
	m.HandleFunc("GET "+cheminTunnels, c.admin(c.pageTunnels))
	m.HandleFunc("POST "+cheminTunnels, c.admin(c.postTunnels))
	m.HandleFunc("GET "+cheminCrowdsec, c.admin(c.pageCrowdsec)) // SPEC § 504
	m.HandleFunc("GET "+cheminCrowdsec+"/alert/{id}", c.admin(c.pageAlerteCrowdsec))
	m.HandleFunc("GET /crowdsec.csv", c.admin(c.csvCrowdsec))
	m.HandleFunc("GET /crowdsec.json", c.admin(c.csvCrowdsec))
	m.HandleFunc("POST "+cheminCrowdsec, c.admin(c.postCrowdsec))
	m.HandleFunc("POST /mail/reports", c.admin(c.postRapportsFichiers))                      // rapports DMARC et TLS (SPEC § 381)
	m.HandleFunc("GET /address", c.admin(c.pageAdresse))                                     // une adresse IP (SPEC § 349)
	m.HandleFunc("GET /mirador-health", c.lecture(c.pageSante))                              // Santé de mirador (SPEC § 121)
	m.HandleFunc("GET /tasks", c.lecture(c.pageTaches))                                      // tâches planifiées (SPEC § 80)
	m.HandleFunc("GET /tasks/error", c.lecture(avecPlace(c.placesPages, c.pageErreurTache))) // « Voir l'erreur » (SPEC § 93)
	m.HandleFunc("POST /tasks", c.admin(c.postTaches))
	m.HandleFunc("GET /backups", c.lecture(c.pageVueSauvegardes)) // sauvegardes (SPEC § 236)
	m.HandleFunc("POST /backups", c.admin(c.postVueSauvegardes))
	// Intégrations et webhooks entrants (SPEC § 256).
	m.HandleFunc("GET /integrations", c.admin(c.pageIntegrations))
	m.HandleFunc("POST /integrations", c.admin(c.postIntegrations))
	m.HandleFunc("GET /integrations/webhooks/new", c.admin(c.pageNouveauWebhook))
	m.HandleFunc("POST /integrations/webhooks/new", c.admin(c.postNouveauWebhook))
	m.HandleFunc("GET /integrations/webhooks/{id}", c.admin(c.pageWebhook))
	m.HandleFunc("POST /integrations/webhooks/{id}", c.admin(c.postWebhook))
	// « Services » renommés « Applications » le 19/11 (SPEC § 65) : les
	// anciennes adresses mènent aux nouvelles.
	m.HandleFunc("GET /applications", c.lecture(c.pageServices))
	m.HandleFunc("GET /services", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/applications", http.StatusMovedPermanently)
	})
	m.HandleFunc("GET "+cheminEnergie, c.lecture(c.pageEnergie)) // SPEC § 433
	m.HandleFunc("POST "+cheminEnergie, c.admin(c.postEnergie))
	m.HandleFunc("GET "+cheminBases, c.lecture(c.pageBases)) // PostgreSQL, MySQL (SPEC § 406)
	m.HandleFunc("GET /data/databases", c.lecture(c.donneesCourbeBase))
	m.HandleFunc("GET /items", c.lecture(c.pageElements))
	m.HandleFunc("GET /probes/{nom}", c.lecture(c.ficheSonde))
	m.HandleFunc("GET /applications/{nom}", c.lecture(c.ficheService))
	m.HandleFunc("GET /services/{nom}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/applications/"+url.PathEscape(r.PathValue("nom")), http.StatusMovedPermanently)
	})
	m.HandleFunc("GET "+cheminPlaceDocker, c.lecture(c.pagePlaceDocker)) // SPEC § 496
	m.HandleFunc("GET /containers/{machine}/{nom}", c.lecture(c.ficheConteneur))
	m.HandleFunc("POST /labels", c.admin(c.postEtiquettes))
	m.HandleFunc("POST /applications", c.admin(c.postServices))
	m.HandleFunc("POST /probes", c.admin(c.postSondes))
	m.HandleFunc("POST /probes/{nom}/test", c.admin(c.postEssaiSonde))
	m.HandleFunc("POST /probes/{nom}/trace", c.admin(c.postTraceSonde))
	m.HandleFunc("GET /machines/{nom}/detail/{quoi}", c.limite(c.detailMachine))
	m.HandleFunc("GET /machines/{nom}/live", c.limite(c.fluxDirect)) // relevés en direct (SPEC § 97)
	m.HandleFunc("GET /machines/add", c.admin(c.pageAjouter))
	m.HandleFunc("POST /machines/token", c.admin(c.postJeton))
	m.HandleFunc("POST /machines/token/revoke", c.admin(c.postRevoquerJeton))
	m.HandleFunc("GET /machines/msi", c.admin(c.telechargerMSI))
	m.HandleFunc("POST /machines/bulk", c.admin(c.postMachinesMasse)) // actions de masse (SPEC § 141)
	m.HandleFunc("POST /machines/device", c.admin(c.postEquipement))
	m.HandleFunc("GET /machines/{nom}", c.limite(c.pageMachine))
	m.HandleFunc("POST /machines/{nom}", c.admin(c.postMachine))
	m.HandleFunc("GET /machines/{nom}/rename", c.admin(c.pageApercuRenommer)) // aperçus, SPEC § 278
	m.HandleFunc("GET /machines/{nom}/delete", c.admin(c.pageApercuSupprimer))
	m.HandleFunc("GET /machines/{nom}/verify", c.admin(c.etatVerification)) // SPEC § 184
	m.HandleFunc("POST /machines/{nom}/probes", c.admin(c.postSondesMachine))
	m.HandleFunc("GET /updates", c.lecture(c.pageMisesAJour))
	m.HandleFunc("GET /system-updates", c.lecture(c.pageMajSysteme))    // paquets du parc (SPEC § 233)
	m.HandleFunc("GET "+cheminDisques, c.lecture(c.pageDisques))        // SPEC § 491
	m.HandleFunc("GET "+cheminTailleVM, c.lecture(c.pageTailleVM))      // SPEC § 492
	m.HandleFunc("GET "+cheminEcheances, c.lecture(c.pageEcheances))    // SPEC § 494
	m.HandleFunc("POST "+cheminEcheances, c.admin(c.postEcheancePerso)) // SPEC § 500
	m.HandleFunc("GET /machines/{nom}/impact", c.lecture(c.pageImpact)) // SPEC § 501
	m.HandleFunc("GET "+cheminReprise, c.admin(c.pageReprise))          // SPEC § 502
	m.HandleFunc("POST "+cheminReprise, c.admin(c.postReprise))
	m.HandleFunc("GET "+cheminRapportParc, c.lecture(c.pageRapportParc)) // SPEC § 495
	m.HandleFunc("GET "+cheminConnexion, c.lecture(c.pageInternet))      // SPEC § 493
	m.HandleFunc("GET "+cheminComparer, c.limite(c.pageComparer))        // SPEC § 499
	m.HandleFunc("GET /inventory", c.lecture(c.pageInventaire))          // matériel et système du parc (SPEC § 248.3)
	m.HandleFunc("POST /updates", c.admin(c.postMisesAJour))
	m.HandleFunc("POST /updates/publish", c.admin(c.postPublier))
	m.HandleFunc("GET /dashboards", c.lecture(c.pageTableaux))
	m.HandleFunc("GET /dashboards/{nom}", c.lecture(c.pageTableau))
	m.HandleFunc("GET /data/chart", c.limite(c.donneesCourbe))
	m.HandleFunc("GET /data/log-volume", c.lecture(c.donneesVolumeLogs))
	m.HandleFunc("GET /data/goto", c.lecture(c.donneesAller))
	m.HandleFunc("GET /data/machine-search", c.admin(c.rechercheMachines)) // sélecteur de machines (SPEC § 216)
	c.routesAlertes()
	c.routesLogs()
	c.routesFlux()
	c.routesBandePassante() // demande du 30/11
	c.routesExplorer()      // demande du 04/12 (SPEC § 149)
	c.routesIpam()          // demande du 08/12 (SPEC § 158)
	c.routesSchema()        // demande du 12/12 (SPEC § 214)
	c.routesTraficWeb()     // demande du 13/12 (SPEC § 219)
	c.routesModeles()
	c.routesModelesPerso()
	c.routesTheme()
	c.routesPush()
	m.HandleFunc("POST /admin-mode/exit", c.lecture(c.postQuitterModeAdmin))
	m.HandleFunc("POST /admin-mode/open", c.admin(c.postOuvrirModeAdmin))
	c.routesReglages()
}

// --- Vue d'ensemble --------------------------------------------------------------

type resumeAlerte struct {
	ID                                    int64
	Regle, Gravite, Machine, Resume, Etat string
	Depuis                                int64
	Acquittee                             bool
	Sourdine                              string
	// Reste : condition « en attente » (vraie, mais pas depuis assez
	// longtemps) : temps avant qu'elle devienne une alerte si elle dure.
	Reste string
	// Prise en charge (SPEC § 30), lue en base (le moteur ne la connaît
	// pas) : par qui, quand, jusqu'à quand (vide = jusqu'à la fin).
	AcquitteePar, AcquitteeLe, AcquitteeJusqua string
	// Absente : la machine n'envoie plus rien depuis ce temps (« 26 h »),
	// l'alerte reste ouverte (SPEC § 46). Vide : données à jour.
	Absente string
	Jours   int // jours entiers depuis le début (SPEC § 281)
}

// separerMasquees : alertes à montrer d'un côté ; de l'autre, celles qui ne
// sont que la conséquence d'une alerte plus grave déjà affichée (machine
// muette qui inhibe ses autres alertes, parent en panne). Retour du 16/11 :
// « un agent muet ne devrait rien remonter d'autre » : elles vont dans un
// bloc replié, ne sont plus comptées ni mêlées aux alertes à traiter.
// Silences et maintenances (choisis à la main) restent affichés tels quels.
func separerMasquees(rs []resumeAlerte) (visibles, masquees []resumeAlerte) {
	for _, r := range rs {
		if sourdineMasque(r.Sourdine) {
			masquees = append(masquees, r)
		} else {
			visibles = append(visibles, r)
		}
	}
	return visibles, masquees
}

// sourdineMasque : raison qui met l'alerte dans le bloc replié. Même règle
// pour les pages, le compteur du menu et la pastille du téléphone.
func sourdineMasque(raison string) bool {
	return notif.SourdineMasque(raison)
}

// separerPrises : alertes à traiter d'un côté, prises en charge de l'autre.
func separerPrises(rs []resumeAlerte) (aTraiter, prises []resumeAlerte) {
	for _, r := range rs {
		if r.Acquittee {
			prises = append(prises, r)
		} else {
			aTraiter = append(aTraiter, r)
		}
	}
	return aTraiter, prises
}

// sansCouleur : une alerte prise en charge ne colore plus sa machine, sauf
// une critique (SPEC § 459). La même règle partout : vue d'ensemble, page
// Machines, ruche, écran mural et schéma réseau.
func sansCouleur(gravite string) bool { return gravite != alertes.Critique }

// infoPrise : prise en charge d'une alerte en cours.
type infoPrise struct {
	Par        string
	Le, Jusqua int64 // millisecondes ; Jusqua 0 = jusqu'à la fin
}

// prisesEnCharge : alertes en cours acquittées, lues en base (une requête).
func (c *Console) prisesEnCharge(ctx context.Context) map[int64]infoPrise {
	out := map[int64]infoPrise{}
	rows, err := c.db.QueryContext(ctx, `SELECT id, acquittee_par, acquittee_le, acquittee_jusqua FROM alertes WHERE etat != 'resolue' AND acquittee_le > 0`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var p infoPrise
		if rows.Scan(&id, &p.Par, &p.Le, &p.Jusqua) == nil {
			out[id] = p
		}
	}
	c.lectureIncomplete(rows.Err(), "prisesEnCharge")
	return out
}

// separerAttente : alertes déclenchées d'un côté, conditions encore « en
// attente » (pas encore des alertes, ni comptées ni notifiées) de l'autre.
func separerAttente(rs []resumeAlerte) (actives, attente []resumeAlerte) {
	for _, r := range rs {
		if r.Etat == "en_attente" {
			attente = append(attente, r)
		} else {
			actives = append(actives, r)
		}
	}
	return actives, attente
}

type donneesAccueil struct {
	LienLinux                    bool // tableau « Serveurs Linux » installé
	Machines, Muettes, EnAttente int
	Critiques, Avertissements    int
	Infos, Actives               int // Actives : alertes actives hors sourdine
	Alertes                      []resumeAlerte
	Attente                      []resumeAlerte          // conditions pas encore des alertes
	Prises                       []resumeAlerte          // prises en charge (acquittées), SPEC § 30
	Masquees                     []resumeAlerte          // conséquences d'une alerte plus grave (bloc replié)
	Sites                        []notif.SiteInjoignable // sites injoignables (SPEC § 39)
	Canaux                       []notif.EtatCanal
	Mode                         string
	DerniereSauvegarde           sauvegarde.Execution
	SauvegardeOK                 bool
	Metriques, Logs              int64
	Parc                         []ligneParc
	Nouveautes                   int // éléments détectés « à valider », tout le parc
	Principal, Secours           notif.EtatCanal
	Plafond                      int64 // plafond total de stockage (réglage « Conservation »)
	PctStockage                  int
	Depuis                       int64
	Chaleur                      []vueChaleur // carte de chaleur du parc sur 24 h (SPEC § 31)
	Vue                          string       // "" (résumé) ou "ruche" (SPEC § 51)
	Ruche                        *vueRuche
	R                            donneesRegarder // bandeau, cases, « À regarder », aperçu (SPEC § 120)
}

func (c *Console) pageAccueil(q *req) {
	// Onglet de l'adresse, sinon celui retenu par le compte (SPEC § 182) :
	// plus de rechargement par le navigateur.
	vue := c.vueRetenue(q, auth.VueAccueil, q.r.URL.Query().Get("vue"))
	c.rendre(q, "accueil", "Vue d'ensemble", "accueil", c.donneesAccueilVue(q, vue))
}

// donneesAccueilVue : résumé ou ruche (onglet, SPEC § 51).
func (c *Console) donneesAccueilVue(q *req, vue string) donneesAccueil {
	d := c.donneesAccueil(q)
	if vue == "ruche" {
		d.Vue = "ruche"
		d.Ruche = c.ruche(q.r.Context(), q.r.URL.Query().Get("ruche"), d.Parc, q.t, q.l)
	}
	return d
}

// fragmentAccueil : même contenu, sans le cadre (rechargé toutes les 60 s).
func (c *Console) fragmentAccueil(q *req) {
	c.afficher(q, http.StatusOK, "accueil-fragment", Page{CSRF: q.s.CSRF, D: c.donneesAccueilVue(q, q.r.URL.Query().Get("vue")),
		ClassesAccueil: classesAccueil(q.u)})
}

const delaiMuette = 5 * time.Minute

func (c *Console) donneesAccueil(q *req) donneesAccueil {
	ctx := q.r.Context()
	d := donneesAccueil{Depuis: c.opt.Debut.UnixMilli(), LienLinux: c.tableau("serveurs-linux") != nil}
	if ms, err := c.machines(ctx); err == nil {
		for _, m := range ms {
			switch m.Statut {
			case "en_attente":
				d.EnAttente++
			case "approuvee":
				d.Machines++
				if q.t.Sub(time.Unix(m.VuLe, 0)) > delaiMuette {
					d.Muettes++
				}
			}
		}
	}
	d.Alertes, d.Attente = separerAttente(c.alertesEnCours(""))
	toutes := d.Alertes // avec celles prises en charge : une critique garde la couleur (SPEC § 459)
	d.Alertes, d.Prises = separerPrises(d.Alertes)
	d.Alertes, d.Masquees = separerMasquees(d.Alertes)
	for _, a := range d.Alertes {
		if a.Etat != "active" || a.Sourdine != "" {
			continue
		}
		switch a.Gravite {
		case alertes.Critique:
			d.Critiques++
		case alertes.Avertissement:
			d.Avertissements++
		default:
			d.Infos++
		}
	}
	if c.opt.Postier != nil {
		d.Canaux, _, _ = c.opt.Postier.Etat()
	}
	if c.opt.Aiguilleur != nil {
		d.Mode = c.opt.Aiguilleur.Mode()
		d.Sites = c.sitesInjoignables(ctx)
	}
	d.DerniereSauvegarde, d.SauvegardeOK, _ = sauvegarde.DerniereReussie(ctx, c.db)
	if c.opt.Metriques != nil {
		b, a := c.opt.Metriques.Taille()
		d.Metriques = b + a
	}
	if c.opt.Logs != nil {
		d.Logs = c.opt.Logs.Taille()
	}
	for _, e := range d.Canaux {
		switch e.Role {
		case "principal":
			d.Principal = e
		case "secours":
			d.Secours = e
		}
	}
	if cons, err := LireConservation(ctx, c.db); err == nil {
		// Une partie sans plafond (0) : ni plafond ni jauge (relecture du
		// 21/11 : la place prise était comparée aux seuls plafonds posés).
		if cons.MaxBrut > 0 && cons.MaxAgrege > 0 && cons.MaxLogs > 0 {
			d.Plafond = cons.MaxBrut + cons.MaxAgrege + cons.MaxLogs
			d.PctStockage = min(100, int(100*(d.Metriques+d.Logs)/d.Plafond))
		}
	}
	d.Actives = d.Critiques + d.Avertissements + d.Infos
	d.Parc = c.parc(q, toutes)
	for _, l := range d.Parc {
		d.Nouveautes += l.Nouveautes
	}
	if ms, err := c.machines(ctx); err == nil {
		d.Chaleur = chaleurEnLangue(q.l, c.chaleurParc(ctx, ms, q.t))
	}
	d.R = c.regarderAccueilL(ctx, q.l, &d, c.majEchecs(ctx), q.t)
	return d
}

// majEchecs : machines dont la dernière mise à jour de l'agent a échoué
// (nom → raison).
func (c *Console) majEchecs(ctx context.Context) map[string]string {
	majEchec := map[string]string{}
	if ms, err := c.machines(ctx); err == nil {
		for _, m := range ms {
			if m.Statut == "approuvee" && m.MajEchec != "" {
				majEchec[m.Nom] = m.MajEchec
			}
		}
	}
	return majEchec
}

// alertesEnCours : alertes en attente ou actives (machine = filtre).
func (c *Console) alertesEnCours(machine string) []resumeAlerte {
	if c.opt.Alertes == nil {
		return nil
	}
	var out []resumeAlerte
	var pour map[string]time.Duration // délais des règles, lus si une condition est en attente
	prises := c.prisesEnCharge(context.Background())
	loc := fuseau.Load()
	for _, a := range c.opt.Alertes.EnCours() {
		if machine != "" && a.Machine() != machine {
			continue
		}
		r := resumeAlerte{ID: a.ID, Regle: a.Regle, Gravite: a.Gravite, Machine: a.Machine(), Resume: a.Resume,
			Etat: a.Etat, Depuis: a.Debut.UnixMilli(), Jours: joursOuverte(a.Debut, c.maintenant())}
		if !a.AbsenteDepuis.IsZero() {
			r.Absente = dureeLisible(c.maintenant().Sub(a.AbsenteDepuis))
		}
		if p, ok := prises[a.ID]; ok {
			r.Acquittee, r.AcquitteePar = true, p.Par
			le := time.UnixMilli(p.Le).In(loc)
			r.AcquitteeLe = le.Format("15:04")
			if le.Format(time.DateOnly) != c.maintenant().In(loc).Format(time.DateOnly) {
				r.AcquitteeLe = le.Format("15:04 (02/01)") // un autre jour
			}
			if p.Jusqua > 0 {
				r.AcquitteeJusqua = time.UnixMilli(p.Jusqua).In(loc).Format("02/01 15:04")
			}
		}
		if a.Etat == "en_attente" {
			if pour == nil {
				pour = map[string]time.Duration{}
				if rs, err := alertes.ListerRegles(context.Background(), c.db); err == nil {
					for _, x := range rs {
						pour[x.Nom] = time.Duration(x.Pour)
					}
				}
			}
			if reste := time.Until(a.Debut.Add(pour[a.Regle])); reste > time.Minute {
				r.Reste = "dans " + dureeLisible(reste)
			} else {
				r.Reste = "bientôt"
			}
		}
		if c.opt.Aiguilleur != nil {
			r.Sourdine = c.opt.Aiguilleur.RaisonSourdine(&a)
		}
		out = append(out, r)
	}
	rang := map[string]int{alertes.Critique: 0, alertes.Avertissement: 1, alertes.Info: 2}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Etat != out[j].Etat {
			return out[i].Etat == "active"
		}
		if rang[out[i].Gravite] != rang[out[j].Gravite] {
			return rang[out[i].Gravite] < rang[out[j].Gravite]
		}
		return out[i].Depuis < out[j].Depuis
	})
	return out
}

// --- Machines --------------------------------------------------------------------

type vueMachine struct {
	flotte.InfoMachine
	Muette   bool
	AValider int // éléments détectés « à valider » (SPEC § 19)
	// Liste (SPEC § 36) : collecteur qui relève cet équipement, et
	// équipement affiché juste sous son collecteur.
	ReleveePar string
	Sous       bool
	// Machine en attente (SPEC § 36) : nom d'hôte trop commun, et demande
	// venue d'un réseau où aucune machine approuvée n'a été vue.
	NomBanal, AdresseInconnue bool
	// Paquets à mettre à jour (filtres « paquets » et « securite » de la
	// page Machines).
	Paquets, PaquetsSecurite int
	// Point orange ou rouge (alerte, disque bientôt plein, paquets de
	// sécurité…) : compté par le filtre « Problèmes » (retour du 26/11 :
	// « À regarder 1 » mais « Problèmes (0) »).
	PointAttention bool
	// AutreAdresse (SPEC § 172) : la machine appelle une autre adresse que
	// l'adresse d'ingestion réglée (Réglages › Interface) : ancienne adresse
	// oubliée dans son agent.conf ? Simple indice, pas compté en problème
	// (un nom interne au réseau local peut être voulu).
	AutreAdresse bool
}

// donneesMachines : page Machines (liste) ; l'ajout est sur sa propre page
// (donneesAjout, /machines/add).
type donneesMachines struct {
	EnAttente, Autres []vueMachine
	TotalAttente      int // machines en attente (toutes)
	// AttenteMaxID : plus grand identifiant des machines en attente affichées
	// ; « Approuver tout » n'approuve que jusque-là (revue du 09/12, M3 : une
	// demande arrivée après l'affichage n'est pas approuvée sans être vue).
	AttenteMaxID   int64
	AttenteCachees int  // en attente au-delà des premières (lien « Voir les N autres »)
	ToutesAttente  bool // ?attente=toutes
	Listes         ListesMachines
	ChoixSites     []string // filtres : Réglages + valeurs des machines
	ChoixGroupes   []string
	Approuvees     int // nombre total, sans filtre
	Sites          int // nombre de sites différents
	Filtres        filtresPage
	Compteurs      compteursFiltres
	Groupes        []groupeMachines
	Cases          casesMachines // cases du haut (SPEC § 120)
	// Grand parc (SPEC § 141) : page compacte, versions pour l'action de masse.
	Compact  bool
	Versions []string // versions d'agent publiées (une fois chacune)
	// Bandeau « autre adresse » (SPEC § 172) : adresse d'ingestion réglée
	// (sans « https:// ») et machines qui en appellent une autre.
	HoteIngestion  string
	AutresAdresses []vueMachine
	// AvecAdresse : une machine au moins a une « Adresse utilisée » ; sinon
	// la colonne du tableau, vide partout, n'est pas montrée (SPEC § 265).
	AvecAdresse bool
}

// donneesAjout : page « Ajouter une machine » (SPEC § 36), en étapes.
type donneesAjout struct {
	Quoi      string         // agent, collecteur, equipement
	Ingestion string         // adresse d'ingestion (Réglages › Interface), vide = à renseigner
	Listes    ListesMachines // sites, types et groupes proposés (Réglages)
	// Collecteurs approuvés (« Relevé par » d'un équipement).
	Collecteurs []string
	// Jeton tout juste créé (affiché une seule fois) et options du script
	// (« --nom », « --sans-logs », « --auto-update »…).
	Jeton, OptionEnvoi string
	OptionsWindows     string   // mêmes choix, pour mirador-agent-install.ps1
	OptionsMSI         string   // mêmes choix, propriétés du paquet MSI (SPEC § 170)
	OptionsFreeBSD     string   // mêmes choix, pour mirador-agent-install-freebsd.sh (SPEC § 175)
	LignesGPO          []string // mêmes choix, dans mirador-deploiement.conf
	// Proxy : proxy sortant de la machine (SPEC § 174), aussi pour
	// télécharger le script (curl -x, Invoke-WebRequest -Proxy).
	Proxy string
	// Deploiement : nombre de machines du jeton de déploiement (0 : usage unique).
	Deploiement int
	// Équipement sans agent (OPNsense / Telegraf) tout juste créé : son
	// token n'est affiché qu'ici, une seule fois.
	Equipement, TokenEquipement string
	EnAttente                   int // machines en attente d'approbation
	// Jetons d'enrôlement encore utilisables, révocables (revue du 09/12, M2).
	Jetons []flotte.JetonActif
}

// quoiAjout : ce qu'on ajoute, ramené aux valeurs admises.
func quoiAjout(s string) string {
	switch s {
	case "collecteur", "equipement":
		return s
	}
	return "agent"
}

func (c *Console) pageMachines(q *req) {
	c.rendre(q, "machines", "Machines", "machines", c.donneesMachines(q))
}

func (c *Console) donneesMachines(q *req) donneesMachines {
	ctx := q.r.Context()
	ms, err := c.machines(ctx)
	if err != nil {
		c.flash(q, "", err.Error())
	}
	u := q.r.URL.Query()
	d := donneesMachines{Filtres: lireFiltresMachines(u.Get("vue"), u.Get("filtre"), u.Get("q")).avecListes(u.Get("site"), u.Get("groupe")),
		ToutesAttente: u.Get("attente") == "toutes"}
	var aValider map[string]int
	if c.lecteur != nil {
		aValider = c.aValider(ctx, q.t)
	}
	releves, _ := flotte.RelevesParCollecteur(ctx, c.db)
	var approuvees []vueMachine
	sites := map[string]bool{}
	for _, m := range ms {
		v := vueMachine{InfoMachine: m, Muette: q.t.Sub(time.Unix(m.VuLe, 0)) > delaiMuette, AValider: aValider[m.Nom],
			ReleveePar: releves[m.Nom]}
		if !perimetreDe(ctx).voit(v.ReleveePar) {
			v.ReleveePar = "" // collecteur hors du périmètre : pas nommé (SPEC § 274)
		}
		switch m.Statut {
		case "en_attente":
			d.EnAttente = append(d.EnAttente, v)
		case "approuvee":
			approuvees = append(approuvees, v)
			if m.Site != "" {
				sites[m.Site] = true
			}
		default:
			d.Autres = append(d.Autres, v)
		}
	}
	// En attente : la plus ancienne demande d'abord, avec ses deux signaux.
	connus := reseauxConnus(approuvees)
	slices.SortStableFunc(d.EnAttente, func(a, b vueMachine) int { return cmp.Compare(a.CreeLe, b.CreeLe) })
	for i := range d.EnAttente {
		m := &d.EnAttente[i]
		m.NomBanal = !m.NomDuJeton && nomBanal(m.Nom)
		m.AdresseInconnue = adresseInconnue(m.IPEnrolement, connus)
	}
	d.TotalAttente = len(d.EnAttente)
	if !d.ToutesAttente && len(d.EnAttente) > attenteVisibles {
		d.AttenteCachees = len(d.EnAttente) - attenteVisibles
		d.EnAttente = d.EnAttente[:attenteVisibles]
	}
	for _, m := range d.EnAttente { // seulement celles qui sont montrées (SPEC § 315)
		d.AttenteMaxID = max(d.AttenteMaxID, m.ID)
	}
	// Tuiles et cases (SPEC § 120) : mesures de la vue d'ensemble (lues
	// avant les filtres : le filtre « paquets » s'en sert).
	mesures := map[string]*ligneParc{}
	if c.lecteur != nil {
		actives, _ := separerAttente(c.alertesEnCours(""))
		for _, l := range c.parc(q, actives) {
			mesures[l.Nom] = &l
		}
	}
	d.HoteIngestion = hoteReglage(lireInterface(ctx, c.db).Ingestion)
	d.AutresAdresses = marquerAutresAdresses(approuvees, d.HoteIngestion)
	for i := range approuvees {
		m := mesures[approuvees[i].Nom]
		if m != nil {
			approuvees[i].Paquets, approuvees[i].PaquetsSecurite = m.Paquets, m.PaquetsSecurite
		}
		approuvees[i].PointAttention = problemeMachine(approuvees[i], m)
	}
	d.Approuvees, d.Sites = len(approuvees), len(sites)
	d.Compteurs = d.Filtres.compter(approuvees)
	d.Groupes = regrouperMachines(approuvees, d.Filtres)
	f := d.Filtres
	if d.Compact = len(approuvees) > seuilCompact && f.Q == "" && f.Site == "" && f.Groupe == "" && f.Filtre == ""; d.Compact {
		compacter(d.Groupes, f)
	}
	d.Listes = c.lireListes(ctx)
	// Filtres Site et Groupe : valeurs des Réglages ET celles des machines
	// (un site « bureau » porté par une machine mais absent des Réglages
	// ne pouvait pas être choisi, revue du 27/11).
	d.ChoixSites, d.ChoixGroupes = slices.Clone(d.Listes.Sites), slices.Clone(d.Listes.Groupes)
	for _, m := range approuvees {
		if m.Site != "" && !slices.Contains(d.ChoixSites, m.Site) {
			d.ChoixSites = append(d.ChoixSites, m.Site)
		}
		if m.Groupe != "" && !slices.Contains(d.ChoixGroupes, m.Groupe) {
			d.ChoixGroupes = append(d.ChoixGroupes, m.Groupe)
		}
	}
	slices.Sort(d.ChoixSites)
	slices.Sort(d.ChoixGroupes)
	if vs, err := flotte.ListerVersions(ctx, c.db); err == nil {
		for _, v := range vs {
			if !slices.Contains(d.Versions, v.Version) {
				d.Versions = append(d.Versions, v.Version)
			}
		}
	}
	for i := range d.Groupes {
		d.Groupes[i].Lignes = tuilesDe(d.Groupes[i].Machines, mesures)
		d.Groupes[i].Tuiles, d.Groupes[i].Petites = separerPetites(d.Groupes[i].Lignes)
		for _, m := range d.Groupes[i].Machines {
			d.AvecAdresse = d.AvecAdresse || m.AdresseVue != ""
		}
	}
	d.Cases = calculerCases(approuvees, mesures, d.TotalAttente)
	return d
}

// pageAjouter : ajout d'une machine, d'un collecteur ou d'un équipement
// (SPEC § 36). Réservée aux administrateurs (elle crée des jetons).
func (c *Console) pageAjouter(q *req) {
	c.rendre(q, "machines-ajouter", "Ajouter une machine", "machines", c.donneesAjout(q, q.r.URL.Query().Get("quoi")))
}

func (c *Console) donneesAjout(q *req, quoi string) donneesAjout {
	ctx := q.r.Context()
	d := donneesAjout{Quoi: quoiAjout(quoi)}
	d.Ingestion = lireInterface(ctx, c.db).Ingestion
	d.Listes = c.lireListes(ctx)
	d.Collecteurs, _ = flotte.Collecteurs(ctx, c.db)
	d.Jetons, _ = flotte.ListerJetonsActifs(ctx, c.db, q.t)
	if ms, err := c.machines(ctx); err == nil {
		for _, m := range ms {
			if m.Statut == "en_attente" {
				d.EnAttente++
			}
		}
	}
	return d
}

// postEquipement : équipement sans agent qui envoie au format InfluxDB
// (OPNsense avec Telegraf, SPEC § 23.10) : machine approuvée tout de suite,
// token affiché une seule fois. Refusé pour un nom existant : on ne
// remplace jamais le token d'une machine en service par ce formulaire.
func (c *Console) postEquipement(q *req) {
	ctx := q.r.Context()
	f := func(k string) string { return strings.TrimSpace(q.r.PostFormValue(k)) }
	nom := strings.ToLower(f("nom"))
	var token string
	err := c.verifierCode(q)
	if err == nil {
		switch {
		case !flotte.FormatNom.MatchString(nom):
			err = errors.New("nom invalide (lettres, chiffres, « . », « _ », « - »)")
		default:
			if _, e := flotte.IDMachine(ctx, c.db, nom); !errors.Is(e, flotte.ErrMachineInconnue) {
				err = fmt.Errorf("la machine %q existe déjà : choisir un autre nom", nom)
			}
		}
	}
	if err == nil {
		err = c.lireListes(ctx).verifierChoix(f("site"), f("env"), f("groupe"), "", "", "")
	}
	if err == nil {
		if _, e := ingestion.LireIPs(f("ips")); e != nil {
			err = fmt.Errorf("adresses autorisées : %w", e)
		}
	}
	// Relevé par un collecteur (SPEC § 23.13) : pas de token, l'équipement
	// est rattaché au collecteur choisi.
	if par := f("collecteur"); err == nil && par != "" {
		var idC int64
		if idC, err = flotte.IDMachine(ctx, c.db, par); err == nil {
			err = flotte.CreerEquipement(ctx, c.db, nom, idC, q.qui(), q.t)
		}
		if err == nil {
			err = flotte.DefinirEtiquettes(ctx, c.db, nom, f("site"), f("env"), f("groupe"), q.qui(), q.t)
			if c.opt.Ingestion != nil {
				c.opt.Ingestion.OublierEquipements()
			}
		}
		c.retour(q, "/machines/"+url.PathEscape(nom), err, fmt.Sprintf("équipement « %s » créé et rattaché au collecteur %s", nom, par))
		return
	}
	if err == nil {
		token, err = flotte.TokenManuel(ctx, c.db, nom, q.qui(), q.t)
	}
	if err == nil {
		err = errors.Join(flotte.DefinirIPs(ctx, c.db, nom, f("ips"), q.qui(), q.t),
			flotte.DefinirEtiquettes(ctx, c.db, nom, f("site"), f("env"), f("groupe"), q.qui(), q.t))
	}
	if err != nil && token == "" {
		c.retour(q, "/machines/add?quoi=equipement", err, "")
		return
	}
	d := c.donneesAjout(q, "equipement")
	d.Equipement, d.TokenEquipement = nom, token
	if err != nil {
		c.flash(q, "", fmt.Sprintf("équipement créé, mais : %s", err.Error()))
	} else {
		c.flash(q, fmt.Sprintf("équipement « %s » créé : copier son jeton maintenant, il n'est affiché qu'ici", nom), "")
	}
	c.rendre(q, "machines-ajouter", "Ajouter une machine", "machines", d)
}

// postRevoquerJeton : le jeton d'enrôlement expire tout de suite (revue du
// 09/12, M2 : jeton de déploiement fuité depuis un partage GPO). Code 2FA
// demandé, comme pour la création ; tracé dans l'audit.
func (c *Console) postRevoquerJeton(q *req) {
	err := c.verifierCode(q)
	if err == nil {
		id, e := strconv.ParseInt(q.r.PostFormValue("id"), 10, 64)
		if e != nil || id <= 0 {
			err = flotte.ErrJetonInconnu
		} else {
			err = flotte.RevoquerJeton(q.r.Context(), c.db, id, q.qui(), q.t)
		}
	}
	c.retour(q, "/machines/add#jetons", err, "Jeton révoqué : plus aucune machine ne peut s'en servir (celles déjà en attente restent à approuver ou refuser)")
}

// formatProxyInstall : proxy des commandes d'installation (SPEC § 174).
// http ou https seulement (Invoke-WebRequest ne connaît pas socks5), sans
// identifiant (il resterait dans l'historique du shell) : collé tel quel
// dans une commande root, d'où cette forme stricte.
var formatProxyInstall = regexp.MustCompile(`^https?://([A-Za-z0-9.-]{1,253}|\[[0-9A-Fa-f:.]{2,45}\]):[0-9]{1,5}$`)

// proxyInstallation vérifie le proxy saisi (vide : pas de proxy).
func proxyInstallation(v string) (string, error) {
	v = strings.TrimSuffix(strings.TrimSpace(v), "/")
	if v == "" {
		return "", nil
	}
	if !formatProxyInstall.MatchString(v) {
		return "", errors.New("proxy : http://hôte:port ou https://hôte:port attendu (sans identifiant : l'ajouter ensuite dans agent.conf)")
	}
	if _, _, err := config.LireProxy(v); err != nil {
		return "", fmt.Errorf("proxy : %w", err)
	}
	return v, nil
}

// postJeton : jeton d'enrôlement à usage unique, affiché une seule fois.
func (c *Console) postJeton(q *req) {
	// Proxy vérifié avant tout : un jeton n'est pas créé pour rien.
	proxy, err := proxyInstallation(q.r.PostFormValue("proxy"))
	if err == nil {
		err = c.verifierCode(q)
	}
	var j string
	deploiement := 0
	if err == nil {
		var d alertes.Duree
		if d, err = alertes.LireDuree(q.r.PostFormValue("duree")); err == nil {
			f := func(k string) string { return strings.TrimSpace(q.r.PostFormValue(k)) }
			etiq := flotte.Etiquettes{Site: f("site"), Env: f("env"), Groupe: f("groupe"), Nom: strings.ToLower(f("nom")),
				TypeMachine: f("type_machine")}
			if err = c.lireListes(q.r.Context()).verifierChoix(f("site"), f("env"), f("groupe"), "", "", ""); err == nil {
				// Plus d'une machine : jeton de déploiement (SPEC § 170).
				if machines, _ := strconv.Atoi(f("machines")); machines > 1 {
					deploiement = machines
					j, err = flotte.CreerJetonDeploiement(q.r.Context(), c.db, time.Duration(d), machines, etiq, q.qui(), q.t)
				} else {
					j, err = flotte.CreerJetonEtiquettes(q.r.Context(), c.db, time.Duration(d), etiq, q.qui(), q.t)
				}
			}
		}
	}
	quoi := quoiAjout(q.r.PostFormValue("type_machine"))
	if err != nil {
		c.retour(q, "/machines/add?quoi="+quoi, err, "")
		return
	}
	// Page affichée directement (pas de redirection) : le jeton n'est
	// jamais gardé en session ni en base en clair. Recharger la page ne
	// recrée rien (le code 2FA ne sert qu'une fois).
	d := c.donneesAjout(q, quoi)
	d.Jeton, d.Deploiement = j, deploiement
	collecteur := d.Quoi == "collecteur"
	// Ce que la machine enverra (modifiable ensuite : Configuration des agents).
	var options, windows, msi, freebsd []string
	// Nom choisi : repris dans la commande, pour que le journal de la machine
	// porte le même nom que l'interface (sinon : son nom d'hôte). Déjà
	// vérifié (lettres, chiffres, « . », « _ », « - ») : sûr dans la commande.
	if nom := strings.ToLower(strings.TrimSpace(q.r.PostFormValue("nom"))); nom != "" && flotte.FormatNom.MatchString(nom) {
		options = append(options, "--nom", nom)
		freebsd = append(freebsd, "--nom", nom)
		windows = append(windows, "-Nom", nom)
		msi = append(msi, "NOM="+nom)
		d.LignesGPO = append(d.LignesGPO, "MIRADOR_NOM="+nom)
	}
	switch q.r.PostFormValue("envoi") {
	case "metriques":
		if collecteur {
			break // le collecteur ne lit pas les logs de sa machine
		}
		options = append(options, "--sans-logs")
		freebsd = append(freebsd, "--sans-logs")
		windows = append(windows, "-SansLogs")
		msi = append(msi, "SANSLOGS=1")
		d.LignesGPO = append(d.LignesGPO, "MIRADOR_JOURNAL=non")
	case "logs":
		if collecteur {
			break
		}
		options = append(options, "--sans-metriques")
		freebsd = append(freebsd, "--sans-metriques")
		windows = append(windows, "-SansMetriques")
		msi = append(msi, "SANSMETRIQUES=1")
		d.LignesGPO = append(d.LignesGPO, "MIRADOR_METRIQUES=non")
	}
	// Mises à jour automatiques signées : décidées sur la machine (option du
	// script, fichier local root), jamais par le serveur seul.
	if q.r.PostFormValue("maj_auto") != "" {
		options = append(options, "--auto-update")
	}
	if proxy != "" {
		d.Proxy = proxy
		options = append(options, "--proxy", proxy)
		freebsd = append(freebsd, "--proxy", proxy)
		windows = append(windows, "-Proxy", proxy)
		msi = append(msi, "PROXY="+proxy)
		d.LignesGPO = append(d.LignesGPO, "MIRADOR_PROXY="+proxy)
	}
	d.OptionEnvoi = strings.Join(options, " ")
	d.OptionsWindows = strings.Join(windows, " ")
	d.OptionsMSI = strings.Join(msi, " ")
	d.OptionsFreeBSD = strings.Join(freebsd, " ")
	if deploiement > 0 {
		c.flash(q, fmt.Sprintf("jeton de déploiement créé : %d machines au plus, il n'est affiché qu'ici", deploiement), "")
	} else {
		c.flash(q, "jeton d'enrôlement créé : à utiliser une seule fois, il n'est affiché qu'ici", "")
	}
	c.rendre(q, "machines-ajouter", "Ajouter une machine", "machines", d)
}

// telechargerMSI : paquet MSI de l'agent Windows (SPEC § 170), pour le
// déposer sur le partage d'une GPO ou dans Intune. Ne contient aucun secret
// (le jeton est passé à part). Administrateurs seulement.
func (c *Console) telechargerMSI(q *req) {
	fd, err := os.Open(flotte.CheminMSI(c.opt.DossierAgent))
	if err != nil {
		http.Error(q.w, "paquet MSI absent de cette image du serveur", http.StatusNotFound)
		return
	}
	defer fd.Close()
	info, err := fd.Stat()
	if err != nil {
		http.Error(q.w, "paquet MSI illisible", http.StatusNotFound)
		return
	}
	q.w.Header().Set("Content-Type", "application/x-msi")
	q.w.Header().Set("Content-Disposition", `attachment; filename="mirador-agent-windows-amd64.msi"`)
	q.w.Header().Set("X-Content-Type-Options", "nosniff")
	envoyerFichier(q.w, q.r, "", info.ModTime(), fd) // délai renouvelé : client lent
}

// definirEtiquettes : site et type pris dans les listes (Réglages › Sites et
// types) ; la valeur actuelle de la machine reste permise.
func (c *Console) definirEtiquettes(q *req, nom string, f func(string) string) error {
	ctx := q.r.Context()
	m, ok := c.machine(q)
	if !ok {
		return errors.New("machine inconnue")
	}
	site, env, groupe := strings.TrimSpace(f("site")), strings.TrimSpace(f("env")), strings.TrimSpace(f("groupe"))
	l, err := c.lireListesSur(ctx)
	if err != nil {
		return err
	}
	if err := l.verifierChoix(site, env, groupe, m.Site, m.Env, m.Groupe); err != nil {
		return err
	}
	// Site ou type proposé par la machine, déjà dans la liste à une majuscule
	// près : celui de la liste est pris (SPEC § 570).
	site, env = premierTexte(dejaEcrit(l.Sites, site), site), premierTexte(dejaEcrit(l.Types, env), env)
	if err := flotte.DefinirEtiquettes(ctx, c.db, nom, site, env, groupe, q.qui(), q.t); err != nil {
		return err
	}
	// Site ou type proposé par la machine et gardé par l'admin : ajouté aux
	// listes (proposé ensuite pour les autres machines).
	ajout := false
	if site != "" && !slices.Contains(l.Sites, site) {
		l.Sites, ajout = append(l.Sites, site), true
	}
	if env != "" && !slices.Contains(l.Types, env) {
		l.Types, ajout = append(l.Types, env), true
	}
	if ajout {
		return c.ecrireListes(ctx, l, q)
	}
	return nil
}

type donneesMachine struct {
	HoteIngestion string // adresse d'ingestion réglée, sans « https:// » (SPEC § 172)
	Listes        ListesMachines
	NomsAnciens   []string // historique rattaché à la machine
	M             vueMachine
	Alertes       []resumeAlerte
	Attente       []resumeAlerte        // conditions pas encore des alertes
	Prises        []resumeAlerte        // prises en charge (SPEC § 30)
	Masquees      []resumeAlerte        // conséquences d'une alerte plus grave (bloc replié)
	Maintenant    *blocMaintenant       // « En ce moment », en direct si possible (SPEC § 29, § 97)
	Gourmands     *vueGourmands         // conteneurs les plus gourmands (SPEC § 31)
	Services      *vueServices          // bloc « Services » (SPEC § 42.2)
	Maj           vueMaj                // bloc « Mise à jour » (SPEC § 44)
	Mirador       *blocMirador          // agent et assistant root (SPEC § 124)
	PareFeu       *vuePareFeu           // bloc « Pare-feu » (SPEC § 136)
	IPv6          *vueIPv6              // bloc « IPv6 globale » (SPEC § 229)
	Paquets       *vuePaquets           // bloc « Paquets à mettre à jour » (SPEC § 42.3)
	Taches        *donneesTaches        // bloc « Tâches planifiées » (SPEC § 80)
	PBS           *vuePBS               // bloc « Proxmox Backup Server » (SPEC § 198)
	Place         *vuePlaceMachine      // ce qui remplit les disques (SPEC § 519)
	Cluster       *vueCluster           // bloc « Cluster Proxmox » (SPEC § 408)
	Materiel      *vueMateriel          // bloc « Matériel » d'une carte de gestion (SPEC § 199)
	Changements   *vueChangements       // bloc « Changements » (SPEC § 47)
	Carnet        *vueCarnet            // carnet d'interventions (SPEC § 498)
	Sondes        *vueSondesMachine     // bloc « Sondes » (SPEC § 60)
	Dernieres     *blocDernieresAlertes // « Dernières alertes » (SPEC § 72)
	Element       *blocElementMachine   // liens et étiquettes (SPEC § 56, § 59)
	Rangees       []vueRangee
	Periode       string
	Periodes      []string
	Versions      []string
	Surv          vueSurveillance      // bloc « À surveiller sur cette machine »
	Identite      identiteMachine      // bandeau sous le nom
	Agent         bool                 // machine avec agent (pas un collecteur)
	TraficWeb     *vueTraficWebMachine // bloc « Trafic web » (SPEC § 219.8), module coché
	// Direct (SPEC § 97) : "ok" (bloc « En direct »), "ancien" (agent trop
	// ancien : le bloc le dit), "" (pas de direct : collecteur, serveur sans direct).
	Direct string
	// Machines voisines (SPEC § 227.7) : précédente et suivante dans la
	// liste des machines approuvées (ordre des noms), "" au bout.
	Precedente, Suivante string
	Modeles              vueModeles // bloc « Modèles » (SPEC § 24)
	Ingestion            string     // adresse d'ingestion (commande de réinstallation)
	// Collecteur (SPEC § 23.13) : équipements relevés et machines qu'on peut
	// lui rattacher ; pour un équipement : le collecteur qui le relève.
	Collecteur  bool
	Equipements []flotte.Equipement
	// CollecteCachee : compte limité, onglet « Collecte » non montré.
	CollecteCachee bool
	Candidats      []string
	RelevePar      string
	// CollecteurNomme : nom du collecteur montré (vide s'il est hors du
	// périmètre d'un compte limité, SPEC § 274).
	CollecteurNomme string
	Syslog          vueSyslog        // bloc « Syslog TLS » d'un collecteur (SPEC § 23.14)
	SNMP            vueSNMP          // bloc « SNMP et sondes » d'un collecteur (SPEC § 23.15)
	Collecte        vueCollecte      // onglet « Collecte » : tableau et cartes (SPEC § 119)
	Token           vueToken         // bloc « Token » : actif ou non, dernier envoi, dernier refus
	Coupures        *vueCoupures     // coupures d'envoi signalées par l'agent (SPEC § 195)
	ErreursAgent    *vueErreursAgent // arrêts imprévus et tâches relancées (SPEC § 559)
	Notes           flotte.Notes     // notes libres (SPEC § 248.1)
	// ResumeSysteme : tuiles en tête de l'onglet « Système » (SPEC § 248.2).
	ResumeSysteme []tuileSysteme
	// Onglets : un chiffre par onglet, avec sa bulle ; ResumeVue : tuiles en
	// tête de « Vue d'ensemble » (SPEC § 261).
	Onglets   ongletsMachine
	ResumeVue []tuileSysteme
	// Frise : 7 jours d'activité sur une ligne (SPEC § 248.4).
	Frise *friseMachine
	// Inventaire : matériel et système lus par l'agent (SPEC § 248.3).
	Inventaire *inventaireMachine
	NotesMax   int
	// Echeances : garantie et fin de support (SPEC § 280) ; nil : module
	// décoché ou machine pas encore approuvée.
	Echeances *echeanceMachine
}

// vueToken : état du token d'une machine (retour du 22/11 : « on ne voit
// pas s'il y en a un de configuré », et Telegraf d'OPNsense refusé sans que
// la page le dise). Envoi et refus : depuis le démarrage du serveur.
type vueToken struct {
	Actifs       int
	CreeLe       int64 // token actif le plus récent
	DernierEnvoi int64 // dernières métriques reçues avec son propre token (0 : aucune)
	Refus        *ingestion.Refus
	// Refus d'adresse (retour du 26/11, dns2 refusé une minute en IPv4 puis
	// revenu en IPv6) : gardé 24 h même si les envois suivants passent, tant
	// que l'adresse n'est pas autorisée ; bouton « Autoriser cette adresse ».
	RefusPasse    bool // des envois ont réussi depuis
	AjoutPossible bool
	// AdressePrivee : l'adresse refusée est privée (ex. 172.18.2.2, réseau
	// Docker du VPS). Ce n'est sans doute pas celle de la machine : l'envoi
	// n'est pas passé par un nginx déclaré dans MIRADOR_PROXY. Pas de bouton
	// « Autoriser cette adresse » ; la page dit de vérifier MIRADOR_PROXY
	// (SPEC § 155).
	AdressePrivee bool
}

// adresseRefuseeDe : l'adresse envoyée par le formulaire doit être celle
// du dernier refus « adresse non autorisée » de la machine, pas encore
// autorisée (on n'ajoute pas n'importe quoi par ce bouton).
func (c *Console) adresseRefuseeDe(q *req, adresse string) (string, error) {
	m, trouvee := c.machine(q)
	if !trouvee || c.opt.Ingestion == nil {
		return "", errors.New("machine inconnue")
	}
	r, ok := c.opt.Ingestion.DernierRefus(m.ID)
	if !ok || r.Motif != motifAdresseRefusee || r.Adresse != adresse {
		return "", errors.New("aucun refus récent pour cette adresse")
	}
	a, err := netip.ParseAddr(adresse)
	if err != nil {
		return "", errors.New("adresse invalide")
	}
	if strings.TrimSpace(m.IPsAutorisees) == "" || adresseAutorisee(adresse, m.IPsAutorisees) {
		return "", errors.New("cette adresse est déjà autorisée")
	}
	if ipPrivee(a) {
		return "", errors.New("adresse privée : vérifier MIRADOR_PROXY ; si la machine envoie vraiment depuis le réseau local, l'ajouter à la main")
	}
	return a.Unmap().String(), nil
}

// dureeRefusAdresse : un refus d'adresse reste affiché ce temps-là.
const dureeRefusAdresse = 24 * time.Hour

const motifAdresseRefusee = "adresse non autorisée"

// ipPrivee : adresse privée (10/8, 172.16/12, 192.168/16, fc00::/7),
// boucle locale ou lien local. Vue d'un serveur sur Internet, c'est presque
// toujours un conteneur du VPS (nginx non déclaré dans MIRADOR_PROXY), pas
// l'adresse de la machine (SPEC § 155).
func ipPrivee(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast()
}

// adresseAutorisee : l'adresse est-elle dans la liste (vide = toutes) ?
func adresseAutorisee(adresse, liste string) bool {
	if strings.TrimSpace(liste) == "" {
		return true
	}
	a, err := netip.ParseAddr(adresse)
	if err != nil {
		return false
	}
	prefixes, err := ingestion.LireIPs(liste)
	if err != nil {
		return false
	}
	for _, p := range prefixes {
		if p.Contains(a.Unmap()) {
			return true
		}
	}
	return false
}

func (c *Console) machine(q *req) (flotte.InfoMachine, bool) {
	nom := q.r.PathValue("nom")
	ms, err := c.machines(q.r.Context())
	if err == nil {
		for _, m := range ms {
			if m.Nom == nom {
				return m, true
			}
		}
	}
	return flotte.InfoMachine{}, false
}

// machinesVoisines : machines approuvées juste avant et juste après nom
// (liste déjà triée par nom, limitée au périmètre du compte), pour aller
// de fiche en fiche sans repasser par la liste (SPEC § 227.7).
func machinesVoisines(ms []flotte.InfoMachine, nom string) (avant, apres string) {
	vu := false
	for _, m := range ms {
		if m.Statut != "approuvee" {
			continue
		}
		if m.Nom == nom {
			vu = true
			continue
		}
		if !vu {
			avant = m.Nom
		} else {
			return avant, m.Nom
		}
	}
	if !vu { // machine en attente ou refusée : pas de voisines
		return "", ""
	}
	return avant, ""
}

func (c *Console) pageMachine(q *req) {
	m, ok := c.machine(q)
	if !ok {
		c.rendreCode(q, http.StatusNotFound, "introuvable", "Machine introuvable", "machines", nil)
		return
	}
	ctx := q.r.Context()
	d := donneesMachine{Listes: c.lireListes(q.r.Context()), M: vueMachine{InfoMachine: m, Muette: q.t.Sub(time.Unix(m.VuLe, 0)) > delaiMuette},
		Periodes: periodesProposees}
	d.HoteIngestion = hoteReglage(lireInterface(ctx, c.db).Ingestion)
	if ms, err := c.machines(ctx); err == nil {
		d.Precedente, d.Suivante = machinesVoisines(ms, m.Nom)
	}
	d.M.AutreAdresse = autreAdresse(m.AdresseVue, d.HoteIngestion)
	d.Alertes, d.Attente = separerAttente(filtrerAlertes(ctx, c.alertesEnCours(m.Nom)))
	d.Alertes, d.Prises = separerPrises(d.Alertes)
	d.Alertes, d.Masquees = separerMasquees(d.Alertes)
	d.NomsAnciens, _ = flotte.AnciensNoms(ctx, c.db, m.ID)
	d.Dernieres = c.dernieresAlertes(ctx, alertes.Filtre{Machines: c.nomsDe(m.Nom)}, "/alerts?machine="+url.QueryEscape(m.Nom), q.t).enLangue(q.l)
	// Sans version : équipement sans agent (Telegraf, SNMP…) : ni direct ni
	// « En ce moment » d'agent (retour du 23/11 : fw affichait « agent trop
	// ancien pour le direct »).
	sansAgent := m.Version == ""
	if m.Type == "agent" && m.Statut == "approuvee" && c.opt.Direct != nil && !sansAgent {
		d.Direct = "ancien"
		if flotte.ACapacite(m.Capacites, protocole.CapaciteDirect) {
			d.Direct = "ok"
		}
	}
	d.Carnet = c.carnetMachine(ctx, m.Nom, q.t)
	if d.Agent = m.Type == "agent" && m.Statut == "approuvee"; d.Agent {
		// Sans agent ni mesures node_* : pas de bloc (blocEnCeMomentL rend nil).
		d.Maintenant = blocEnCeMomentL(m.Nom, d.Direct, c.enCeMomentL(ctx, m, q.t, q.l), q.l)
		d.Gourmands = c.gourmands(ctx, m, q.t).enLangue(q.l)
		var ech []alertes.Echantillon
		d.Surv, ech = c.surveillanceL(ctx, m, q.t, q.l)
		if c.traficWebActif() {
			d.TraficWeb = c.traficWebMachine(ctx, q, m)
		}
		d.Identite = c.identiteL(ctx, m, ech, q.t, q.l)
		d.Inventaire = inventaireDe(ech, d.Identite.nbCoeurs, q.l)
		d.Services = c.servicesMachineL(ctx, m, d.Surv, q.t, q.l)
		d.Paquets = c.paquetsMachineL(ctx, m, q.t, q.l)
		d.Taches = c.tachesMachine(q, m.Nom)
		d.PBS = c.pbsDe(ctx, q, m.Nom)
		d.Place = c.placeDe(ctx, q, m.Nom, d.Alertes)
		d.Cluster = c.clusterDe(ctx, q, m.Nom)
		d.Changements = c.changementsMachineL(ctx, m.Nom, q.t, q.l)
		_, releveur, _ := flotte.CollecteurDe(ctx, c.db, m.ID)
		d.Sondes = c.sondesMachineL(ctx, m, releveur, q.t, q.l)
		if d.Sondes != nil && !q.admin() {
			// Cibles sans identifiants ni requête (SPEC § 181, revue du 10/12).
			for i := range d.Sondes.Sondes {
				d.Sondes.Sondes[i].Cible = essais.CibleSansSecret(d.Sondes.Sondes[i].Cible)
			}
		}
		if d.Sondes != nil && perimetreDe(ctx) != nil {
			// Collecteurs hors du périmètre : pas nommés (SPEC § 316).
			for i := range d.Sondes.Sondes {
				d.Sondes.Sondes[i].Depuis = perimetreDe(ctx).texteFaiteDepuis(q.l, d.Sondes.Sondes[i].Depuis)
			}
			d.Sondes.Depuis, d.Sondes.DepuisDefaut = nil, ""
		}
		d.Element = c.elementMachine(ctx, m.Nom)
		if d.Element != nil && perimetreDe(ctx) != nil {
			// Compte limité : pas de lien vers une machine hors de son
			// périmètre (« relevé par… », SPEC § 274). Copie : la liste
			// des éléments est partagée entre comptes.
			e := *d.Element
			e.Liens = slices.DeleteFunc(slices.Clone(e.Liens), func(l lienElement) bool {
				return strings.HasPrefix(l.Lien, "/machines/") && !perimetreDe(ctx).voit(l.Nom)
			})
			d.Element = &e
		}
		if d.Paquets != nil {
			// Ouvert d'office quand l'alerte des mises à jour de sécurité est
			// en cours, ou dès qu'un paquet de sécurité attend (SPEC § 248.2 :
			// l'onglet montrait le bloc fermé avec « 1 de sécurité »).
			d.Paquets.Ouvrir = d.Paquets.NbSecurite > 0
			for _, a := range d.Alertes {
				if a.Regle == "MisesAJourSecuriteEnAttente" {
					d.Paquets.Ouvrir = true
				}
			}
		}
		d.ResumeSysteme = resumeSystemeL(&d, q.l)
		d.Modeles = c.vueModelesMachineL(ctx, q.l, m, q.t)
		d.Ingestion = lireInterface(ctx, c.db).Ingestion
	}
	if (m.Type == "agent" || m.Type == "collecteur") && m.Statut == "approuvee" {
		d.Maj = c.majMachine(ctx, m, q.t)
		// « mirador sur cette machine » (SPEC § 124) : les deux morceaux.
		d.Mirador = c.blocMiradorMachineL(ctx, m, d.Maj, q.t, q.l)
	}
	if m.Type == "collecteur" {
		d.Collecteur = true
		// Compte limité à un site ou à un groupe : seulement ses équipements ;
		// l'onglet « Collecte » (noms et adresses de tout ce que relève le
		// collecteur) lui est caché (SPEC § 176, § 274).
		d.CollecteCachee = perimetreDe(ctx) != nil
		d.Equipements, _ = flotte.EquipementsDe(ctx, c.db, m.ID)
		d.Equipements = slices.DeleteFunc(d.Equipements, func(e flotte.Equipement) bool { return !perimetreDe(ctx).voit(e.Nom) })
		d.Candidats = c.candidatsEquipement(ctx, m.ID)
		d.Ingestion = lireInterface(ctx, c.db).Ingestion
		d.Syslog = c.syslogAvecAvancementL(ctx, m, q.t, q.l)
		d.SNMP = c.snmpDe(ctx, m)
		d.Collecte = c.collecteDe(ctx, m, d.Equipements, d.Syslog, d.SNMP, q.r.URL.Query().Get("pour"), q.r.URL.Query().Get("ajout"), q.r.URL.Query().Get("snmp"), q.t).enLangue(q.l)
		if !q.admin() {
			// Adresses des exporteurs sans identifiants ni requête (SPEC § 304).
			for i := range d.Collecte.Exporteurs.Liste {
				d.Collecte.Exporteurs.Liste[i].Adresse = essais.CibleSansSecret(d.Collecte.Exporteurs.Liste[i].Adresse)
			}
		}
	} else {
		_, d.RelevePar, _ = flotte.CollecteurDe(ctx, c.db, m.ID)
		if perimetreDe(ctx).voit(d.RelevePar) {
			d.CollecteurNomme = d.RelevePar
		}
		if d.RelevePar != "" {
			d.Materiel = c.materielDe(ctx, q, m.Nom) // carte de gestion (SPEC § 199)
		}
	}
	d.Token = c.vueTokenDe(ctx, m)
	d.Notes, _ = flotte.LireNotes(ctx, c.db, m.ID)
	d.NotesMax = flotte.NotesMax
	d.Echeances = c.echeances(ctx, q.l, m.Nom, q.t)[m.Nom]
	if m.Type == "agent" || m.Type == "collecteur" {
		d.Coupures = c.coupuresDe(ctx, q, m.ID)
		d.ErreursAgent = c.erreursAgentDe(ctx, q, m)
	}
	d.Frise = c.friseMachineL(ctx, m.Nom, d.Coupures, q.t, q.l)
	d.PareFeu = c.pareFeuDe(ctx, q.l, m, d.RelevePar, q.t)
	d.IPv6 = c.ipv6De(ctx, m, d.RelevePar, q.t)
	// Tableau de la page : celui de l'équipement s'il est relevé par un
	// collecteur (NAS Synology en SNMP, contrôleur UniFi), sinon les courbes
	// Linux de l'agent. Retour du 22/11 : la page d'un équipement montrait
	// les courbes Linux, vides, alors que ses données arrivaient.
	// Équipement sans agent (aucune version) : OPNsense par Telegraf aussi
	// (retour du 22/11 : « comment remonter les métriques de fw ? »).
	// Les deux si l'équipement a aussi un agent (contrôleur UniFi installé sur
	// une VM, retour du 22/12, SPEC § 297) : courbes Linux d'abord.
	type choixTableau struct{ nom, variable, valeur string }
	choix := []choixTableau{{"serveurs-linux", "instance", m.Nom}}
	if d.RelevePar != "" || m.Version == "" {
		var e choixTableau
		e.nom, e.variable, e.valeur = c.tableauEquipement(ctx, m.Nom, q.t)
		switch {
		case m.Version == "":
			choix[0] = e
		case e.nom != choix[0].nom:
			choix = append(choix, e)
		}
	}
	// Collecteur : courbes Linux de sa machine, comme une machine à agent
	// (retour du 22/11 : « comme pour les linux »), limitées à ce qu'il
	// mesure (ressources, disques, réseau).
	collecteurLinux := m.Type == "collecteur" && m.Statut == "approuvee"
	if collecteurLinux {
		// Direct : collecteur 0.6.13 et suivants (capacité annoncée) ; plus
		// ancien, les moyennes des 5 dernières minutes seulement.
		if c.opt.Direct != nil && flotte.ACapacite(m.Capacites, protocole.CapaciteDirect) {
			d.Direct = "ok"
		}
		d.Maintenant = blocEnCeMomentL(m.Nom, d.Direct, c.enCeMomentL(ctx, m, q.t, q.l), q.l)
	}
	for _, x := range choix {
		t, _ := c.tableauOuCatalogue(x.nom)
		if t == nil || (m.Type != "agent" && !collecteurLinux) {
			continue
		}
		// Période de l'adresse, sinon celle retenue par le compte (SPEC § 182).
		v := url.Values{"periode": {c.periodeRetenue(q).Get("periode")}}
		if x.variable != "" {
			v.Set(x.variable, x.valeur)
		}
		vals, periode, duree, err := lireFiltres(t, v)
		if err != nil {
			continue
		}
		d.Periode = periode
		garder := map[string]bool{}
		for _, r := range t.Rangees {
			if r.Titre != "Vue d'ensemble" {
				garder[r.Titre] = !collecteurLinux || r.Titre == "Ressources" || r.Titre == "Disques" || r.Titre == "Réseau"
			}
		}
		d.Rangees = ajouterRangees(d.Rangees, c.evaluerTableauL(ctx, q.l, t, vals, periode, duree, q.t, garder), t.Titre)
	}
	// Courbes de la machine : avec ses alertes et événements (SPEC § 31).
	for ri := range d.Rangees {
		for pi := range d.Rangees[ri].Panneaux {
			if vp := &d.Rangees[ri].Panneaux[pi]; vp.Courbe != "" {
				vp.Courbe += "&annoter=1"
			}
		}
	}
	if vs, err := flotte.ListerVersions(ctx, c.db); err == nil {
		vu := map[string]bool{}
		for _, v := range vs {
			if !vu[v.Version] {
				vu[v.Version] = true
				d.Versions = append(d.Versions, v.Version)
			}
		}
	}
	// Chiffres des onglets et tuiles de « Vue d'ensemble » (SPEC § 261) :
	// calculés une fois tous les blocs lus.
	d.Onglets = ongletsMachineL(&d, q.l)
	d.ResumeVue = resumeVueL(&d, q.l)
	c.rendre(q, "machine", m.Nom, "machines", d)
}

// ajouterRangees met les rangées d'un second tableau à la suite. Un titre
// déjà pris (« Réseau ») reçoit le nom de son tableau : les titres servent
// d'ancres dans la page, deux fois le même casserait le choix « Quoi ».
func ajouterRangees(avant, apres []vueRangee, tableau string) []vueRangee {
	pris := map[string]bool{}
	for _, r := range avant {
		pris[r.Titre] = true
	}
	for _, r := range apres {
		if pris[r.Titre] {
			if r.francais != "" {
				r.francais += " (" + tableau + ")"
			}
			r.Titre += " (" + tableau + ")"
		}
		avant = append(avant, r)
	}
	return avant
}

// tableauEquipement : tableau d'un équipement relevé par un collecteur,
// choisi d'après ses mesures, et la variable qui le filtre sur lui (vide :
// pas de filtre). Sans mesure reconnue : courbes Linux (agent).
// Recherche sur une journée (revue du 27/11) : un équipement muet depuis
// plus de 15 min basculait sur la vue Linux, juste quand on en a besoin.
func (c *Console) tableauEquipement(ctx context.Context, nom string, t time.Time) (tableau, variable, valeur string) {
	for _, x := range []struct{ expr, tableau, variable string }{
		{`count(last_over_time(systemStatus{job="snmp", instance=` + strconv.Quote(nom) + `}[1d]))`, "synology", "nas"},
		{`count(last_over_time(mirador_onduleur_source{instance=` + strconv.Quote(nom) + `}[1d]))`, "onduleur", "onduleur"},
		{`count(last_over_time(up{job="unifi", instance=` + strconv.Quote(nom) + `}[1d]))`, "unifi", ""},
	} {
		if e, err := c.instant(ctx, x.expr, t); err == nil && len(e) > 0 {
			return x.tableau, x.variable, nom
		}
	}
	// OPNsense (Telegraf) : le tableau filtre sur l'étiquette « host » que
	// Telegraf pose (nom d'hôte du pare-feu), pas sur le nom dans mirador.
	if e, err := c.instant(ctx, `max by (host) (last_over_time(cpu_usage_idle{cpu="cpu-total", instance=`+strconv.Quote(nom)+`}[1d]))`, t); err == nil && len(e) > 0 {
		if h := e[0].Etiquettes.Get("host"); h != "" {
			return "opnsense", "host", h
		}
	}
	return "serveurs-linux", "instance", nom
}

// vueTokenDe : état du token d'une machine.
func (c *Console) vueTokenDe(ctx context.Context, m flotte.InfoMachine) vueToken {
	v := vueToken{Actifs: m.TokensActifs}
	if m.TokensActifs > 0 {
		v.CreeLe, _ = flotte.TokenCreeLe(ctx, c.db, m.ID)
	}
	if c.opt.Ingestion != nil {
		v.DernierEnvoi, _ = c.opt.Ingestion.DerniereReception(m.ID)
		if r, ok := c.opt.Ingestion.DernierRefus(m.ID); ok {
			adresse := r.Motif == motifAdresseRefusee && !adresseAutorisee(r.Adresse, m.IPsAutorisees)
			switch {
			case r.T > v.DernierEnvoi:
				v.Refus = &r // refus plus récent que le dernier envoi réussi
			case adresse && c.maintenant().Sub(time.Unix(r.T, 0)) < dureeRefusAdresse:
				v.Refus, v.RefusPasse = &r, true
			}
			if v.Refus != nil && adresse {
				ip, err := netip.ParseAddr(r.Adresse)
				v.AdressePrivee = err == nil && ipPrivee(ip)
				v.AjoutPossible = !v.AdressePrivee
			}
		}
	}
	return v
}

// candidatsEquipement : machines approuvées qu'on peut rattacher à ce
// collecteur (ni collecteur, ni déjà rattachées à lui).
func (c *Console) candidatsEquipement(ctx context.Context, collecteur int64) []string {
	ms, err := c.machines(ctx)
	if err != nil {
		return nil
	}
	deja := map[string]bool{}
	if eqs, err := flotte.EquipementsDe(ctx, c.db, collecteur); err == nil {
		for _, q := range eqs {
			deja[q.Nom] = true
		}
	}
	var out []string
	for _, m := range ms {
		if m.Statut == "approuvee" && m.Type != "collecteur" && !deja[m.Nom] {
			out = append(out, m.Nom)
		}
	}
	return out
}

// retourVerifierSur : page où revenir après « Vérifier maintenant » (une
// alerte ou une machine de cette console seulement).
func retourVerifierSur(r string) bool {
	// /alerts?vue=… : page Alertes (bouton sur chaque ligne, SPEC § 184).
	if !strings.HasPrefix(r, "/alerts/") && !strings.HasPrefix(r, "/alerts?") && !strings.HasPrefix(r, "/machines/") {
		return false
	}
	return !strings.ContainsAny(r, "\\\r\n") && !strings.Contains(r, "//") && len(r) < 300
}

// actionsMachine2FA : actions de la page machine qui demandent le code 2FA
// (brief). Table du paquet, lue seulement (revue du 16/12, SPEC § 230.4 :
// elle était recréée à chaque requête).
// « surveillance » change la configuration de l'agent : même règle que la
// page « Configuration des agents » (revue de sécurité du 11/11).
var actionsMachine2FA = map[string]bool{"token": true, "revoquer": true, "supprimer": true, "refuser": true, "ips": true, "cible": true,
	"surveillance": true, "empreinte": true, "ips_ajouter": true,
	// Approuver donne un token ; le site et le groupe décident de la
	// configuration de l'agent et des comptes qui voient la machine
	// (SPEC § 315).
	"approuver": true, "etiquettes": true,
	// Pare-feu (SPEC § 136) : couper la lecture masquerait des attaques.
	"parefeu": true,
	// Modèles : changent la configuration de l'agent et les alertes.
	"modeles": true,
	// Équipements d'un collecteur : changent ce qu'il a le droit d'envoyer.
	"rattacher": true, "detacher": true,
	// Mise à jour forcée (SPEC § 44) : installe la version assignée hors fenêtre.
	"maj_forcer": true,
	// Syslog et certificat d'un collecteur (SPEC § 23.14).
	"syslog": true, "syslog_retirer": true, "certificat_renouveler": true,
	// NetFlow d'un collecteur (SPEC § 146) : écoute et pare-feu autorisés à
	// envoyer, comme le syslog (oubliés jusqu'ici : modifiables sans code).
	"netflow": true, "netflow_retirer": true, "exportateur_ajouter": true, "exportateur_retirer": true,
	// SNMP et sondes d'un collecteur (SPEC § 23.15).
	"snmp": true, "snmp_retirer": true, "sondes": true, "unifi": true, "unifi_retirer": true,
	"sonde_ajouter": true, "sonde_retirer": true, "emetteur_ajouter": true, "emetteur_retirer": true,
	// Leazone (DHCP) d'un collecteur (SPEC § 163) : comme UniFi.
	"leazone": true, "leazone_retirer": true,
	// Exporteurs Prometheus d'un collecteur (SPEC § 178).
	"prom": true, "prom_retirer": true,
	// Cartes de gestion d'un collecteur (SPEC § 199).
	"bmc": true, "bmc_retirer": true, "bmc_epingler": true,
	// Hôtes VMware d'un collecteur (SPEC § 214.8).
	"vsphere": true, "vsphere_retirer": true, "vsphere_epingler": true,
	// Serveurs Veeam, Commvault et NAS Synology d'un collecteur (SPEC § 257, 628).
	"sauvapi": true, "sauvapi_retirer": true, "sauvapi_epingler": true}

// postMachine : toutes les actions sur une machine.
func (c *Console) postMachine(q *req) {
	ctx := q.r.Context()
	nom := q.r.PathValue("nom")
	action := q.r.PostFormValue("action")
	vers := "/machines/" + url.PathEscape(nom)
	f := q.r.PostFormValue
	ok := "fait"
	var err error
	supprimee := false // machine effacée de la base (action « supprimer »)
	if actionsMachine2FA[action] {
		if err = c.verifierCode(q); err != nil {
			c.retour(q, vers, err, "")
			return
		}
	}
	if action == "modeles" {
		m, trouvee := c.machine(q)
		if !trouvee {
			c.retour(q, "/machines", errors.New("machine inconnue"), "")
			return
		}
		n, err := c.enregistrerModelesMachine(q, m)
		c.retour(q, vers+"#modeles", err, fmt.Sprintf("modèles enregistrés (%d changement(s)) : configuration envoyée à l'agent, règles actives sous une minute", n))
		return
	}
	switch action {
	case "verifier":
		// « Vérifier maintenant » (SPEC § 127) : rien de modifié, rien de
		// lancé sur la machine (l'agent relit, comme d'habitude), pas de
		// code 2FA. Une fois par minute au plus et par machine.
		if r := f("retour"); retourVerifierSur(r) {
			vers = r
		}
		var id int64
		if id, err = flotte.IDMachine(ctx, c.db, nom); err == nil {
			if d := q.t.Sub(flotte.VerificationDe(id)); d < time.Minute {
				err = fmt.Errorf("vérification déjà demandée il y a %s : une par minute au plus", dureeLisible(d.Round(time.Second)))
			} else {
				flotte.DemanderVerification(id, q.t)
				// Alertes réévaluées quand le relevé (puis l'assistant root) est arrivé.
				if c.opt.Alertes != nil {
					for _, apres := range []time.Duration{6 * time.Second, 25 * time.Second} {
						time.AfterFunc(apres, c.opt.Alertes.Reveiller)
					}
				}
				ok = "vérification demandée : résultat dans quelques secondes"
			}
		}
		// Page Alertes (SPEC § 184) : envoyé par le script, sans recharger
		// la page ; il suit ensuite l'état (GET …/verify).
		if q.r.Header.Get("X-Requested-With") == "mirador" {
			if err != nil {
				repondreJSON(q.w, http.StatusOK, map[string]any{"ok": false, "message": q.T(err.Error())})
			} else {
				repondreJSON(q.w, http.StatusOK, map[string]any{"ok": true, "message": q.T(ok)})
			}
			return
		}
	case "actualiser":
		// Relecture de la configuration et relance de l'assistant root
		// (SPEC § 22) : rien de modifié, pas de code 2FA.
		var id int64
		if id, err = flotte.IDMachine(ctx, c.db, nom); err == nil {
			flotte.DemanderActualisation(id, q.t)
			ok = "actualisation demandée : la machine relit sa configuration et relance l'assistant root (environ 1 min, puis recharger la page)"
		}
	case "approuver":
		// Nom, site, type et groupe : ceux du jeton (ou proposés par la
		// machine), corrigeables ici avant d'approuver.
		if nouveau := strings.ToLower(strings.TrimSpace(f("nouveau_nom"))); nouveau != "" && nouveau != nom {
			if err = flotte.Renommer(ctx, c.db, nom, nouveau, q.qui(), q.t); err == nil {
				c.suivreNoms(ctx)
				nom, vers = nouveau, "/machines"
				q.r.SetPathValue("nom", nouveau)
			}
		}
		if err == nil && q.r.PostForm.Has("site") {
			err = c.definirEtiquettes(q, nom, f)
		}
		if err == nil {
			err = flotte.Approuver(ctx, c.db, nom, f("avec_ip") != "", q.qui(), q.t)
		}
		ok = "machine approuvée : elle reçoit son jeton à sa prochaine demande"
	case "refuser":
		err = flotte.Refuser(ctx, c.db, nom, q.qui(), q.t)
		ok = "machine refusée"
	case "etiquettes":
		err = c.definirEtiquettes(q, nom, f)
		ok = "site, type et groupe enregistrés"
	case "empreinte":
		lier := f("lier") == "oui"
		err = flotte.LierEmpreinte(ctx, c.db, nom, lier, q.qui(), q.t)
		ok = "jeton lié à cette machine : il sera refusé s'il est présenté par une autre"
		if !lier {
			ok = "le jeton n'est plus lié à la machine"
		}
	case "surveillance":
		if m, trouve := c.machine(q); !trouve {
			err = flotte.ErrMachineInconnue
		} else {
			err = c.postSurveillance(q, m)
			c.oublierAValider() // compteur du menu recalculé
		}
		vers += "#surveillance"
		ok = "choix enregistrés : la machine les applique à sa prochaine demande (5 min au plus)"
	case "notes":
		// Notes libres (SPEC § 248.1) : pas de code 2FA (rien ne change sur
		// la machine ni dans les alertes), mais réservé aux administrateurs.
		err = flotte.DefinirNotes(ctx, c.db, nom, f("notes"), q.qui(), q.t)
		ok = "notes enregistrées"
		vers += "#notes"
	case "carnet", "carnet_retirer":
		// Carnet d'interventions (SPEC § 498) : comme les notes, sans code 2FA.
		vers += "#carnet"
		ok, err = c.postCarnet(q, nom, action)
	case "echeances":
		// Garantie et fin de support (SPEC § 280) : comme les notes, pas de
		// code 2FA (rien ne change sur la machine ni dans les alertes).
		err = c.postEcheances(ctx, q, nom)
		ok = "garantie et fin de support enregistrées"
		vers += "#echeances"
	case "renommer":
		nouveau := strings.TrimSpace(f("nouveau"))
		if err = flotte.Renommer(ctx, c.db, nom, nouveau, q.qui(), q.t); err == nil {
			c.suivreNoms(ctx)
			vers = "/machines/" + url.PathEscape(nouveau)
			ok = "machine renommée : les nouvelles données arrivent sous ce nom (l'historique garde l'ancien)"
		}
	case "parefeu":
		ok, err = c.postPareFeu(q, nom)
		vers += "#parefeu"
	case "ips":
		err = flotte.DefinirIPs(ctx, c.db, nom, f("ips"), q.qui(), q.t)
		ok = "adresses autorisées enregistrées"
	case "ips_ajouter":
		// « Autoriser cette adresse » (retour du 26/11) : seulement l'adresse
		// du dernier refus de cette machine, ajoutée à la liste existante.
		var adresse string
		if adresse, err = c.adresseRefuseeDe(q, f("adresse")); err == nil {
			m, _ := c.machine(q)
			err = flotte.DefinirIPs(ctx, c.db, nom, m.IPsAutorisees+", "+adresse, q.qui(), q.t)
			ok = fmt.Sprintf("%s autorisée pour le jeton de %s", adresse, nom)
		}
	case "revoquer":
		err = flotte.Revoquer(ctx, c.db, nom, q.qui(), q.t)
		ok = "jetons révoqués : la machine ne peut plus envoyer"
	case "token":
		var tok string
		if tok, err = flotte.TokenManuel(ctx, c.db, nom, q.qui(), q.t); err == nil {
			ok = fmt.Sprintf("nouveau jeton (affiché une seule fois ; l'ancien est révoqué) : %s", tok)
		}
	case "maj_forcer":
		var id int64
		vers += "#maj"
		if id, err = flotte.IDMachine(ctx, c.db, nom); err == nil {
			if err = flotte.ForcerMaj(ctx, c.db, id, q.qui(), q.t); err == nil {
				ok = "mise à jour demandée : l'agent vérifie tout de suite (moins d'une minute), télécharge la version assignée, la vérifie (signature) et redémarre : la nouvelle version s'affiche dès son premier battement. Recharger la page dans une minute."
			}
		}
	case "cible":
		var id int64
		if id, err = flotte.IDMachine(ctx, c.db, nom); err == nil {
			v := f("version")
			if v == "bloquer" {
				m, _ := c.machine(q)
				v = m.Version
				if v == "" {
					err = errors.New("version actuelle inconnue (aucun battement)")
					break
				}
				ok = fmt.Sprintf("mises à jour bloquées sur cette machine (version %s gardée)", v)
			} else if v == "" {
				ok = "version propre retirée : la machine suit celle du parc"
			} else {
				ok = fmt.Sprintf("version %s assignée à cette machine", v)
			}
			err = flotte.DefinirCible(ctx, c.db, id, v, q.qui(), q.t)
		}
	case "syslog", "syslog_retirer", "certificat_renouveler", "emetteur_ajouter", "emetteur_retirer":
		m, trouve := c.machine(q)
		if !trouve || m.Type != "collecteur" {
			err = errors.New("ce n'est pas un collecteur")
			break
		}
		vers += "#syslog"
		ok, err = c.postSyslog(q, m, action)
	case "netflow", "netflow_retirer", "exportateur_ajouter", "exportateur_retirer":
		// NetFlow du collecteur (SPEC § 146), carte de l'onglet « Collecte ».
		m, trouve := c.machine(q)
		if !trouve || m.Type != "collecteur" {
			err = errors.New("ce n'est pas un collecteur")
			break
		}
		vers += "#netflow"
		ok, err = c.postNetFlow(q, m, action)
	case "leazone", "leazone_retirer":
		// Leazone (DHCP) du collecteur (SPEC § 163), carte de l'onglet « Collecte ».
		m, trouve := c.machine(q)
		if !trouve || m.Type != "collecteur" {
			err = errors.New("ce n'est pas un collecteur")
			break
		}
		vers += "#leazone"
		ok, err = c.postLeazone(q, m, action)
	case "bmc", "bmc_retirer", "bmc_epingler":
		// Cartes de gestion du collecteur (SPEC § 199), carte de l'onglet « Collecte ».
		m, trouve := c.machine(q)
		if !trouve || m.Type != "collecteur" {
			err = errors.New("ce n'est pas un collecteur")
			break
		}
		vers += "#bmc"
		ok, err = c.postBmc(q, m, action)
	case "vsphere", "vsphere_retirer", "vsphere_epingler":
		// Hôtes VMware du collecteur (SPEC § 214.8), carte de l'onglet « Collecte ».
		m, trouve := c.machine(q)
		if !trouve || m.Type != "collecteur" {
			err = errors.New("ce n'est pas un collecteur")
			break
		}
		vers += "#vsphere"
		ok, err = c.postVSphere(q, m, action)
	case "sauvapi", "sauvapi_retirer", "sauvapi_epingler":
		// Serveurs de sauvegarde du collecteur (SPEC § 257), carte de l'onglet « Collecte ».
		m, trouve := c.machine(q)
		if !trouve || m.Type != "collecteur" {
			err = errors.New("ce n'est pas un collecteur")
			break
		}
		vers += "#sauvapi"
		ok, err = c.postSauvAPI(q, m, action)
	case "prom", "prom_retirer":
		// Exporteurs Prometheus du collecteur (SPEC § 178), carte de l'onglet « Collecte ».
		m, trouve := c.machine(q)
		if !trouve || m.Type != "collecteur" {
			err = errors.New("ce n'est pas un collecteur")
			break
		}
		vers += "#exporteurs"
		ok, err = c.postExporteur(q, m, action)
	case "snmp", "snmp_retirer", "sondes", "unifi", "unifi_retirer", "sonde_ajouter", "sonde_retirer":
		m, trouve := c.machine(q)
		if !trouve || m.Type != "collecteur" {
			err = errors.New("ce n'est pas un collecteur")
			break
		}
		// Ancre : la carte de la méthode (nouvelle page du 22/11).
		vers += map[string]string{"unifi": "#unifi", "unifi_retirer": "#unifi", "sondes": "#sondes-cert",
			"sonde_ajouter": "#sondes-cert", "sonde_retirer": "#sondes-cert"}[action]
		if !strings.Contains(vers, "#") {
			vers += "#snmp"
		}
		ok, err = c.postSNMP(q, m, action)
	case "rattacher", "detacher":
		// Page du collecteur : l'équipement choisi ; page de l'équipement :
		// lui-même (détacher).
		var idC, idE int64
		eq := strings.TrimSpace(f("equipement"))
		if eq == "" {
			eq = nom
		}
		if idE, err = flotte.IDMachine(ctx, c.db, eq); err != nil {
			break
		}
		vers += "#equipements"
		if action == "detacher" {
			err = flotte.DetacherEquipement(ctx, c.db, idE, q.qui(), q.t)
			ok = fmt.Sprintf("%s n'est plus relevé par un collecteur", eq)
			break
		}
		if idC, err = flotte.IDMachine(ctx, c.db, nom); err == nil {
			err = flotte.RattacherEquipement(ctx, c.db, idC, idE, q.qui(), q.t)
			ok = fmt.Sprintf("%s rattaché : le collecteur reçoit sa nouvelle liste tout de suite", eq)
		}
	case "supprimer":
		ok, supprimee, err = c.supprimerMachine(ctx, q, nom, f("historique") != "", f("logs"))
		vers = "/machines"
	default:
		err = errors.New("action inconnue")
	}
	// supprimee : la machine est partie même si le ménage des métriques ou
	// des logs a échoué ensuite ; les caches sont vidés quand même (revue
	// du 16/12, SPEC § 230.2 : avant, son token restait accepté en cache).
	if (err == nil || supprimee) && c.opt.Ingestion != nil {
		c.opt.Ingestion.Auth().Oublier() // effet immédiat sur les tokens
		// Liste des équipements par collecteur relue aussi après un
		// détachement ou une suppression (relecture du 21/11 : seul le
		// rattachement la vidait).
		// Renommage aussi (revue du 25/12) : les données au nouveau nom
		// étaient refusées jusqu'à la relecture de la liste.
		if action == "rattacher" || action == "detacher" || action == "supprimer" || action == "renommer" || action == "approuver" {
			c.opt.Ingestion.OublierEquipements()
		}
	}
	// Machine supprimée ou renommée (retour du 08/12, SPEC § 156) : ses
	// alertes (ancien nom) se ferment tout de suite, avant le retour à la
	// page. « approuver » peut aussi renommer.
	if (err == nil || supprimee) && c.opt.Alertes != nil && (action == "supprimer" || action == "renommer" || action == "approuver") {
		c.opt.Alertes.MachinesChangees(ctx)
		c.oublierRetirees() // et ses données ne sont plus lues (SPEC § 160)
	}
	if supprimee {
		c.suivreNoms(ctx)
	}
	if supprimee && c.opt.OublierChangements != nil {
		c.opt.OublierChangements()
	}
	c.retour(q, vers, err, ok)
}

// supprimerMachine : la machine et ce qui est rangé sous son numéro ou son
// nom (flotte.Supprimer, SPEC § 228), puis, au choix : son historique de
// métriques, et ses logs (« garder », « cacher » tout de suite, ou
// « effacer » du disque en fond). Ses anciens noms sont visés aussi : ses
// logs et courbes d'avant un renommage lui appartiennent.
//
// supprimee : vrai dès que la machine est effacée de la base, même si la
// suite (métriques, logs) échoue : l'appelant vide alors ses caches.
func (c *Console) supprimerMachine(ctx context.Context, q *req, nom string, metriques bool, logs string) (ok string, supprimee bool, err error) {
	noms := []string{nom}
	if id, err := flotte.IDMachine(ctx, c.db, nom); err == nil {
		anciens, _ := flotte.AnciensNoms(ctx, c.db, id)
		noms = append(noms, anciens...)
	}
	if err := flotte.Supprimer(ctx, c.db, nom, q.qui(), q.t); err != nil {
		return "", false, err
	}
	var faits []string
	if metriques && c.opt.Metriques != nil {
		motif := make([]string, len(noms))
		for i, n := range noms {
			motif[i] = regexp.QuoteMeta(n)
		}
		if err := c.opt.Metriques.Effacer(ctx, labels.MustNewMatcher(labels.MatchRegexp, "instance", strings.Join(motif, "|"))); err != nil {
			return "", true, err
		}
		faits = append(faits, "métriques supprimées")
	}
	if c.opt.Logs != nil {
		for _, n := range noms {
			var err error
			switch logs {
			case "effacer":
				err = c.opt.Logs.Effacer(n, q.t)
			case "garder":
			default: // « cacher » (choix proposé d'office)
				err = c.opt.Logs.Masquer(n, q.t)
			}
			if err != nil {
				return "", true, err
			}
		}
		switch logs {
		case "effacer":
			faits = append(faits, "logs cachés, suppression sur le disque en cours")
		case "garder":
			faits = append(faits, "logs gardés jusqu'à la fin de leur conservation")
		default:
			faits = append(faits, "logs cachés")
		}
	}
	if len(faits) == 0 {
		return "machine supprimée", true, nil
	}
	// Modèle traduit (« machine supprimée : %s ») ; la valeur, jointe ici,
	// est elle-même une phrase du catalogue (6 combinaisons possibles).
	return fmt.Sprintf("machine supprimée : %s", strings.Join(faits, ", ")), true, nil
}

// --- Mises à jour des agents --------------------------------------------------------

type donneesMaj struct {
	Versions    []flotte.VersionPubliee
	Absents     map[string]bool // programmes manquants sur le disque (archive restaurée)
	Cible       string
	Fenetre     flotte.Fenetre
	Machines    []flotte.InfoMachine
	Cles        []cleVue  // clés publiques de signature (posées sur les machines à l'installation)
	NouvelleCle string    // empreinte de la clé qui remplacera l'actuelle (SPEC § 579)
	Suivi       *suiviCle // qui l'a déjà (SPEC § 581) ; nil : pas de nouvelle clé
	Depot       string    // dépôt GitHub des versions signées
	Choix       []string  // versions publiées, sans doublon (une ligne par architecture dans Versions)
	Import      vueImport
	Garder      int // versions récentes gardées (réglage, 1 à 10)
	// Dernières versions publiées sur GitHub (SPEC § 37), proposées dans
	// une liste ; ListeGitHub : message si la liste n'a pas pu être lue.
	Proposees   []versionProposee
	ListeGitHub string
	Vue         vueMajParc // page revue le 21/11 (SPEC § 109)
	// Déploiement par vagues (SPEC § 141) ; listes pour le formulaire ;
	// Site : filtre du tableau des machines.
	Deploiement *flotte.Deploiement
	Vagues      []flotte.EtatVague
	Ecartees    *flotte.EtatVague // machines hors du compte, tout le parc (nil : aucune)
	Listes      ListesMachines
	Site        string
}

// versionProposee : une version de GitHub dans la liste d'import.
type versionProposee struct {
	Tag, Date string
	Importee  bool // déjà publiée ici
}

// versionsProposees : nombre de versions de GitHub proposées (choix du 16/11).
const versionsProposees = 5

// cacheVersionsGitHub : liste gardée 10 min (1 min après un échec) pour ne
// pas interroger GitHub à chaque affichage de la page.
type cacheVersionsGitHub struct {
	mu     sync.Mutex
	depot  string
	vs     []flotte.VersionGitHub
	err    error
	expire time.Time
}

// versionsGitHub : dernières versions du dépôt, depuis le cache si possible.
func (c *Console) versionsGitHub(ctx context.Context, depot string, t time.Time) ([]flotte.VersionGitHub, error) {
	c.versionsGH.mu.Lock()
	defer c.versionsGH.mu.Unlock()
	if c.versionsGH.depot == depot && t.Before(c.versionsGH.expire) {
		return c.versionsGH.vs, c.versionsGH.err
	}
	vs, err := flotte.DernieresVersionsGitHub(ctx, c.sourceGitHub, depot, versionsProposees)
	if lecturePassagere(ctx, err) {
		return vs, err // page quittée : ce n'est pas la réponse de GitHub
	}
	duree := 10 * time.Minute
	if err != nil {
		duree = time.Minute
	}
	c.versionsGH.depot, c.versionsGH.vs, c.versionsGH.err, c.versionsGH.expire = depot, vs, err, t.Add(duree)
	return vs, err
}

type cleVue struct{ Valeur, Empreinte string }

// vueImport : dernier import depuis GitHub (affiché dans la page).
type vueImport struct {
	EnCours  bool
	Tag      string
	Resultat string
	Erreur   bool
	Le       time.Time
}

// etatImport : vueImport protégée (un seul import à la fois).
type etatImport struct {
	mu sync.Mutex
	v  vueImport
}

func (e *etatImport) lire() vueImport {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.v
}

// lancerImport : import en arrière-plan (téléchargement de ~20 Mo depuis
// GitHub : trop long pour une requête derrière nginx). Faux si un import est
// déjà en cours.
func (c *Console) lancerImport(depot, tag, qui string, toutes bool) bool {
	c.importMaj.mu.Lock()
	if c.importMaj.v.EnCours {
		c.importMaj.mu.Unlock()
		return false
	}
	c.importMaj.v = vueImport{EnCours: true, Tag: tag, Le: c.maintenant()}
	c.importMaj.mu.Unlock()
	go func() {
		ctx, fin := context.WithTimeout(context.Background(), 5*time.Minute)
		defer fin()
		// Seulement les architectures du parc, sauf demande contraire (SPEC § 22.6).
		src := c.sourceGitHub
		if !toutes {
			src.Architectures, _ = flotte.ArchitecturesParc(ctx, c.db)
		}
		var archs []string
		var err error
		func() {
			defer gardien.RattraperErreur("import d'une version", &err)
			archs, err = flotte.ImporterGitHub(ctx, c.db, filepath.Join(c.opt.Donnees, "versions"), src,
				depot, tag, flotte.ParGitHub(qui, depot), c.maintenant())
		}()
		res := ""
		if len(archs) > 0 {
			res = fmt.Sprintf("importée et signature vérifiée : %s", strings.Join(archs, ", "))
		}
		if err != nil {
			if res != "" {
				res += " ; "
			}
			res += err.Error()
			c.journal.Warn("import d'une version depuis GitHub", "depot", depot, "version", tag, "erreur", err)
		} else {
			c.journal.Info("version importée depuis GitHub", "depot", depot, "version", tag, "architectures", archs)
		}
		c.importMaj.mu.Lock()
		c.importMaj.v = vueImport{Tag: tag, Resultat: res, Erreur: err != nil, Le: c.maintenant()}
		c.importMaj.mu.Unlock()
	}()
	return true
}

func (c *Console) pageMisesAJour(q *req) {
	ctx := q.r.Context()
	var d donneesMaj
	var e1, e2, e3, e4 error
	d.Versions, e1 = flotte.ListerVersions(ctx, c.db)
	d.Absents = map[string]bool{}
	for _, v := range d.Versions {
		if _, err := os.Stat(filepath.Join(c.opt.Donnees, "versions", v.Fichier())); errors.Is(err, fs.ErrNotExist) { // #nosec G703 -- valeurs vérifiées à la publication
			d.Absents[v.Fichier()] = true
		}
	}
	d.Cible, e2 = flotte.CibleGlobale(ctx, c.db)
	d.Fenetre, e3 = flotte.LireFenetre(ctx, c.db)
	d.Machines, e4 = c.machines(ctx)
	vu := map[string]bool{}
	for _, v := range d.Versions {
		if !vu[v.Version] {
			vu[v.Version] = true
			d.Choix = append(d.Choix, v.Version)
		}
	}
	d.Import = c.importMaj.lire()
	var e7 error
	d.Garder, e7 = flotte.LireGarderVersions(ctx, c.db)
	var e6 error
	d.Depot, e6 = flotte.LireDepot(ctx, c.db)
	cles, e5 := flotte.LireClesPubliques(ctx, c.db)
	for _, k := range cles {
		d.Cles = append(d.Cles, cleVue{k, majagent.EmpreinteCle(k)})
	}
	nouvelle, e8 := flotte.LireNouvelleCle(ctx, c.db)
	if nouvelle != nil {
		d.NouvelleCle = majagent.EmpreinteCle(nouvelle.Cle)
		d.Suivi = construireSuiviCle(d.Machines, d.NouvelleCle, q.t)
		d.Suivi.Serveur = c.serveurSansCle(d.NouvelleCle)
	}
	if err := errors.Join(e1, e2, e3, e4, e5, e6, e7, e8); err != nil {
		c.flash(q, "", err.Error())
	}
	// Liste des versions de GitHub : seulement pour les admins (eux seuls
	// importent) ; en cas d'échec, le champ à taper reste là.
	if q.admin() && e6 == nil {
		if vs, err := c.versionsGitHub(ctx, d.Depot, q.t); err != nil {
			d.ListeGitHub = q.Tf("Liste des versions de GitHub indisponible (%s) : taper le numéro", q.T(err.Error()))
		} else {
			for _, v := range vs {
				p := versionProposee{Tag: v.Tag, Importee: vu[strings.TrimPrefix(v.Tag, "v")] || vu[v.Tag]}
				if !v.Date.IsZero() {
					p.Date = v.Date.In(fuseau.Load()).Format("02/01/2006")
				}
				d.Proposees = append(d.Proposees, p)
			}
		}
	}
	filtre := q.r.URL.Query().Get("etat")
	if !slices.Contains([]string{majAJour, majRetard, majEchec}, filtre) {
		filtre = ""
	}
	d.Site = strings.TrimSpace(q.r.URL.Query().Get("site"))
	d.Listes = c.lireListes(ctx)
	if !slices.Contains(d.Listes.Sites, d.Site) {
		d.Site = "" // site inconnu : tout le parc, comme le choix « Tous » montré
	}
	if dep, err := flotte.LireDeploiement(ctx, c.db); err == nil && dep != nil {
		d.Deploiement, d.Vagues = dep, flotte.EtatsVagues(dep, d.Machines, q.t)
		// La dernière vague est tout le parc : elle a les machines de toutes.
		if n := len(d.Vagues); n > 0 && len(d.Vagues[n-1].Fixees)+len(d.Vagues[n-1].SansProgramme) > 0 {
			d.Ecartees = &d.Vagues[n-1]
		}
	}
	construireVueMaj(&d, filtre)
	c.rendre(q, "maj", "Mises à jour des agents", "machines", d)
}

func (c *Console) postMisesAJour(q *req) {
	ctx := q.r.Context()
	err := c.verifierCode(q)
	ok := "fait"
	if err == nil {
		switch q.r.PostFormValue("action") {
		case "cible":
			err = flotte.DefinirCible(ctx, c.db, 0, q.r.PostFormValue("version"), q.qui(), q.t)
			ok = "version assignée à toutes les machines sans version propre"
		case "essayer":
			// Étape 2 (SPEC § 109) : la version sur une seule machine.
			var id int64
			if id, err = flotte.IDMachine(ctx, c.db, q.r.PostFormValue("machine")); err == nil {
				err = flotte.DefinirCible(ctx, c.db, id, q.r.PostFormValue("version"), q.qui(), q.t)
			}
			ok = fmt.Sprintf("version assignée à %s : elle se met à jour dans la fenêtre horaire (ou tout de suite avec « Mettre à jour maintenant »)", q.r.PostFormValue("machine"))
		case "vagues":
			// Déploiement par vagues (SPEC § 141) : essai, groupe, site, tout.
			var vs []flotte.Vague
			for _, x := range []struct{ genre, cle string }{{"machine", "essai"}, {"groupe", "groupe"}, {"site", "site"}} {
				if v := strings.TrimSpace(q.r.PostFormValue(x.cle)); v != "" {
					vs = append(vs, flotte.Vague{Genre: x.genre, Valeur: v})
				}
			}
			err = flotte.LancerDeploiement(ctx, c.db, q.r.PostFormValue("version"), vs, q.qui(), q.t)
			ok = "déploiement lancé : chaque vague attend que la précédente soit saine (30 min sans échec)"
		case "vagues_pause", "vagues_reprise":
			err = flotte.PauseDeploiement(ctx, c.db, q.r.PostFormValue("action") == "vagues_pause", q.qui(), q.t)
			ok = map[bool]string{true: "déploiement en pause", false: "déploiement repris"}[q.r.PostFormValue("action") == "vagues_pause"]
		case "vagues_arret":
			err = flotte.ArreterDeploiement(ctx, c.db, q.qui(), q.t)
			ok = "déploiement arrêté (les versions déjà assignées restent)"
		case "reessayer_echecs":
			ms, e := c.machines(ctx)
			err = e
			n := 0
			for _, m := range ms {
				if err == nil && m.Statut == "approuvee" && m.MajEchec != "" {
					if e := flotte.ForcerMaj(ctx, c.db, m.ID, q.qui(), q.t); e != nil {
						err = e
						break
					}
					n++
				}
			}
			ok = fmt.Sprintf("mise à jour redemandée à %d machine(s)", n)
		case "forcer":
			var id int64
			if id, err = flotte.IDMachine(ctx, c.db, q.r.PostFormValue("machine")); err == nil {
				err = flotte.ForcerMaj(ctx, c.db, id, q.qui(), q.t)
			}
			ok = fmt.Sprintf("mise à jour demandée à %s : elle vérifie dans la minute", q.r.PostFormValue("machine"))
		case "depot":
			err = flotte.DefinirDepot(ctx, c.db, q.r.PostFormValue("depot"), q.qui(), q.t)
			ok = "dépôt des versions enregistré"
		case "importer":
			var depot string
			if depot, err = flotte.LireDepot(ctx, c.db); err == nil {
				// Version tapée à la main (« autre ») avant celle de la liste.
				tag := strings.TrimSpace(q.r.PostFormValue("tag_autre"))
				if tag == "" {
					tag = strings.TrimSpace(q.r.PostFormValue("tag"))
				}
				if !c.lancerImport(depot, tag, q.qui(), q.r.PostFormValue("toutes") != "") {
					err = errors.New("un import est déjà en cours")
				}
				ok = "import lancé : recharger la page dans quelques secondes"
			}
		case "versions_gardees":
			var n int
			if n, err = strconv.Atoi(q.r.PostFormValue("nombre")); err == nil {
				err = flotte.DefinirGarderVersions(ctx, c.db, n, q.qui(), q.t)
			} else {
				err = errors.New("versions gardées : un nombre de 1 à 10")
			}
			ok = "nombre de versions gardées enregistré (appliqué au prochain nettoyage, au plus tard dans 24 h)"
		case "supprimer_version":
			v := q.r.PostFormValue("version")
			err = flotte.SupprimerVersion(ctx, c.db, filepath.Join(c.opt.Donnees, "versions"), v, q.qui(), q.t)
			ok = fmt.Sprintf("version %s supprimée (réimportable depuis GitHub)", v)
		case "cles":
			err = flotte.DefinirClesPubliques(ctx, c.db, q.r.PostFormValue("cles"), q.qui(), q.t)
			ok = "clé publique enregistrée : elle sera posée sur les machines installées à partir de maintenant"
		case "nouvelle_cle":
			if strings.TrimSpace(q.r.PostFormValue("document")) == "" {
				err = errors.New("document vide")
				break
			}
			err = flotte.DefinirNouvelleCle(ctx, c.db, q.r.PostFormValue("document"), q.qui(), q.t)
			ok = "nouvelle clé enregistrée : les machines la prendront avec la première version signée par elle"
		case "nouvelle_cle_retirer":
			err = flotte.DefinirNouvelleCle(ctx, c.db, "", q.qui(), q.t)
			ok = "nouvelle clé retirée : les machines qui l'ont déjà la gardent"
		case "fenetre":
			fe := flotte.Fenetre{Active: q.r.PostFormValue("active") != "", Debut: q.r.PostFormValue("debut"),
				Fin: q.r.PostFormValue("fin"), Fuseau: q.r.PostFormValue("fuseau")}
			err = flotte.EcrireFenetre(ctx, c.db, fe, q.qui(), q.t)
			ok = "fenêtre de mise à jour enregistrée"
		default:
			err = errors.New("action inconnue")
		}
	}
	c.retour(q, "/updates", err, ok)
}

// TailleMaxPublication : binaire de l'agent (~8 Mo). Sous 32 Mio, Go garde
// tout le formulaire en mémoire : aucun fichier temporaire (l'image Docker
// n'a pas de /tmp et son système de fichiers est en lecture seule).
const TailleMaxPublication = 30 << 20

// postPublier : manifeste signé (mirador-release) + binaire. Le serveur
// revérifie la signature ; il ne signe jamais.
func (c *Console) postPublier(q *req) {
	err := func() error {
		if err := q.r.ParseMultipartForm(32 << 20); err != nil {
			return fmt.Errorf("envoi illisible (30 Mo au plus) : %w", err)
		}
		defer q.r.MultipartForm.RemoveAll() //nolint:errcheck // fichiers temporaires
		if err := c.verifierCode(q); err != nil {
			return err
		}
		lire := func(champ string, max int64) ([]byte, error) {
			fh, _, err := q.r.FormFile(champ)
			if err != nil {
				return nil, fmt.Errorf("%s manquant", champ)
			}
			defer fh.Close()
			var b bytes.Buffer
			if _, err := io.Copy(&b, io.LimitReader(fh, max+1)); err != nil {
				return nil, err
			}
			if int64(b.Len()) > max {
				return nil, fmt.Errorf("%s trop gros", champ)
			}
			return b.Bytes(), nil
		}
		brutM, err := lire("manifeste", 64<<10)
		if err != nil {
			return err
		}
		bin, err := lire("binaire", TailleMaxPublication)
		if err != nil {
			return err
		}
		var m protocole.Manifeste
		dec := json.NewDecoder(bytes.NewReader(brutM))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&m); err != nil {
			return fmt.Errorf("manifeste illisible : %w", err)
		}
		// Nouvelles signatures (SPEC § 580) : facultatives.
		if q.r.MultipartForm.File["signatures"] != nil {
			brutS, err := lire("signatures", signature.TailleMaxFichier)
			if err != nil {
				return err
			}
			if m.Signatures, err = signature.Lire(brutS); err != nil {
				return err
			}
		}
		return flotte.Publier(q.r.Context(), c.db, filepath.Join(c.opt.Donnees, "versions"), &m, bin, q.qui(), q.t)
	}()
	c.retour(q, "/updates", err, "version publiée (signature vérifiée)")
}

// --- Tableau des machines de la vue d'ensemble ------------------------------------------

// ligneParc : une machine, son état et ses chiffres du moment.
type ligneParc struct {
	Nom, Site, Env, Groupe string
	Etat, ClasseEtat       string // texte et classe du badge
	Etincelle              string // points de la petite courbe CPU (6 h)
	CPU, Memoire, Disque   string
	DisquePlein            bool
	VuLe                   int64
	rang                   int
	// Barres (0 à 100, -1 = pas de valeur) et leur couleur (ok, attention, erreur).
	PctCPU, PctMemoire, PctDisque int
	ClasseCPU, ClasseMemoire      string
	ClasseDisque                  string
	PleinDans                     string // « plein dans 12 j » : disque le plus pressé (SPEC § 31)
	PleinOu                       string // lequel : « /var », « Volume 1 (RAID) » (SPEC § 458)
	PleinUrgent                   bool   // moins de 7 jours
	Alertes                       int    // alertes actives hors sourdine, sans les Prises
	AlerteNom                     string // la plus grave, la première si égalité (SPEC § 546)
	AlerteID                      int64
	Prises                        int    // prises en charge, sans les critiques (voir sansCouleur)
	ClasseAlertes                 string // gravité la plus forte
	Nouveautes                    int    // éléments détectés « à valider »
	Muette                        bool
	// Mises à jour de paquets (apt) : -1 = pas de valeur (pas Debian/Ubuntu,
	// ou réglage « Mises à jour » retiré).
	Paquets, PaquetsSecurite int
	Redemarrage              bool // /run/reboot-required présent
}

// barre : pourcentage entier et couleur d'une barre de la vue d'ensemble
// (vert sous 70 %, orange de 70 à 85 %, rouge au-dessus).
func barre(m map[string]float64, nom string) (int, string) {
	v, ok := m[nom]
	// Infini (division par zéro côté calcul) : pas de valeur, comme le
	// texte « — » à côté (avant : barre pleine, SPEC § 235.9).
	if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
		return -1, ""
	}
	p := int(math.Round(math.Max(0, math.Min(100, v))))
	switch {
	case p >= 85:
		return p, "erreur"
	case p >= 70:
		return p, "attention"
	}
	return p, "ok"
}

// Requêtes de la vue d'ensemble (celles du tableau « Serveurs Linux »).
//
// Équipements sans agent (retour du 22/11 : « collecteur-lan, fw et nas
// n'ont pas les mêmes infos » que les machines à agent) : mêmes jauges,
// tirées de ce qu'ils envoient, en repli (« or ») quand il n'y a pas de
// node_* pour l'instance :
//   - OPNsense (Telegraf) : cpu_usage_idle, mem_used_percent, disk_used_percent ;
//   - SNMP (UCD-SNMP-MIB, NAS Synology…) : ssCpuIdle, memAvailReal +
//     tampons + cache sur memTotalReal, et volumes RAID (Synology) ;
//   - le collecteur envoie ses node_* lui-même (0.6.12).
//
// Coût : les mêmes requêtes, un peu plus longues ; rien si ces séries
// n'existent pas.
const (
	exprCPU = `100 * (1 - avg by (instance) (rate(node_cpu_seconds_total{mode="idle"}[5m])))` +
		` or (100 - max by (instance) (cpu_usage_idle{cpu="cpu-total"}))` +
		` or (100 - max by (instance) (ssCpuIdle{job="snmp"}))`
	exprCPU6h   = `100 * (1 - avg by (instance) (rate(node_cpu_seconds_total{mode="idle"}[10m])))`
	exprMemoire = `100 * (1 - max by (instance) (node_memory_MemAvailable_bytes) / max by (instance) (node_memory_MemTotal_bytes))` +
		` or max by (instance) (mem_used_percent)` +
		` or (100 * (1 - (max by (instance) (memAvailReal{job="snmp"}) + max by (instance) (memBuffer{job="snmp"}) + max by (instance) (memCached{job="snmp"})) / max by (instance) (memTotalReal{job="snmp"} > 0)))`
	exprDisque = `max by (instance) (100 * (1 - node_filesystem_avail_bytes{fstype!~"tmpfs|overlay|squashfs|ramfs|nsfs|fuse.lxcfs"} / node_filesystem_size_bytes{fstype!~"tmpfs|overlay|squashfs|ramfs|nsfs|fuse.lxcfs"}))` +
		` or max by (instance) (disk_used_percent{fstype!~"devfs|fdescfs|tmpfs|nullfs|procfs"})` +
		` or max by (instance) (100 * (1 - raidFreeSize{job="snmp"} / (raidTotalSize{job="snmp"} > 0)))`
	// Mises à jour de paquets : dernière valeur des 3 dernières heures
	// (l'agent les compte toutes les quelques heures seulement).
	exprPaquets         = `max by (instance) (last_over_time(apt_upgrades_pending[3h]))`
	exprPaquetsSecurite = `max by (instance) (last_over_time(apt_upgrades_security_pending[3h]))`
	exprRedemarrage     = `max by (instance) (last_over_time(node_reboot_required[15m]))`
)

// parc : une ligne par machine approuvée, les plus en difficulté d'abord.
func (c *Console) parc(q *req, actives []resumeAlerte) []ligneParc {
	return c.parcAvec(q, actives, true)
}

// parcLeger : état et CPU seulement (registre des éléments, fiches) ; une
// requête de métriques au lieu de neuf (relecture du 21/11 : chaque fiche
// recalculait toute la vue d'ensemble pour trouver un seul élément).
func (c *Console) parcLeger(q *req) []ligneParc {
	actives, _ := separerAttente(c.alertesEnCours(""))
	return c.parcAvec(q, actives, false)
}

func (c *Console) parcAvec(q *req, actives []resumeAlerte, complet bool) []ligneParc {
	ctx := q.r.Context()
	ms, err := c.machines(ctx)
	if err != nil {
		return nil
	}
	pire := map[string]string{}
	nombre, prises := map[string]int{}, map[string]int{}
	premiere := map[string]resumeAlerte{}
	for _, a := range actives {
		if a.Etat != "active" || a.Sourdine != "" {
			continue
		}
		if a.Acquittee && sansCouleur(a.Gravite) {
			prises[a.Machine]++
			continue
		}
		nombre[a.Machine]++
		if p := pire[a.Machine]; p == "" || a.Gravite == alertes.Critique && p != alertes.Critique {
			pire[a.Machine], premiere[a.Machine] = a.Gravite, a
		}
	}
	valeurs := func(expr string) map[string]float64 {
		out := map[string]float64{}
		if !complet && expr != exprCPU {
			return out
		}
		if ech, err := c.instantParc(ctx, expr, q.t); err == nil {
			for _, e := range ech {
				out[e.Etiquettes.Get("instance")] = e.Valeur
			}
		}
		return out
	}
	cpu, mem, disque := valeurs(exprCPU), valeurs(exprMemoire), valeurs(exprDisque)
	paquets, securite, redemarrage := valeurs(exprPaquets), valeurs(exprPaquetsSecurite), valeurs(exprRedemarrage)
	var plein map[string]disquePresse
	var courbes map[string]string
	var nouveautes map[string]int
	if complet {
		plein = pleinDansMachine(fusionPrevisions(c.previsionsDisques(ctx, strings.Replace(filtreDisques, `instance=~"$instance", `, "", 1), q.t),
			c.previsionsRAID(ctx, q.t)))
		courbes = c.etincelles(ctx, q.t)
		// Compte « à valider » gardé 60 s, le même que le menu et la page
		// Machines (relecture du 21/11 : relu à chaque rechargement).
		nouveautes = c.aValider(ctx, q.t)
	}
	pct := func(m map[string]float64, nom string) string {
		if v, ok := m[nom]; ok {
			return q.V(formater(v, "percent", &zero))
		}
		return "—"
	}
	var out []ligneParc
	for _, m := range ms {
		if m.Statut != "approuvee" {
			continue
		}
		l := ligneParc{Nom: m.Nom, Site: m.Site, Env: m.Env, Groupe: m.Groupe, VuLe: m.VuLe, Etincelle: courbes[m.Nom],
			CPU: pct(cpu, m.Nom), Memoire: pct(mem, m.Nom), Disque: pct(disque, m.Nom), DisquePlein: disque[m.Nom] >= 90}
		l.PctCPU, l.ClasseCPU = barre(cpu, m.Nom)
		l.PctMemoire, l.ClasseMemoire = barre(mem, m.Nom)
		l.PctDisque, l.ClasseDisque = barre(disque, m.Nom)
		if d, ok := plein[m.Nom]; ok {
			l.PleinDans, l.PleinOu, l.PleinUrgent = pleinDans(d.jours), d.ou, d.jours < 7
		}
		l.Alertes, l.Prises, l.Nouveautes = nombre[m.Nom], prises[m.Nom], nouveautes[m.Nom]
		if a, ok := premiere[m.Nom]; ok {
			l.AlerteNom, l.AlerteID = libelleRegle(a.Regle), a.ID
		}
		l.Paquets, l.PaquetsSecurite = -1, 0
		if v, ok := paquets[m.Nom]; ok {
			l.Paquets, l.PaquetsSecurite = int(v), int(securite[m.Nom])
		}
		l.Redemarrage = redemarrage[m.Nom] > 0
		switch pire[m.Nom] {
		case alertes.Critique:
			l.ClasseAlertes = "erreur"
		case "":
		default:
			l.ClasseAlertes = "attention"
		}
		switch {
		case q.t.Sub(time.Unix(m.VuLe, 0)) > delaiMuette:
			l.Muette = true
			l.Etat, l.ClasseEtat, l.rang = "Muette", "", 1
		case pire[m.Nom] == alertes.Critique:
			l.Etat, l.ClasseEtat, l.rang = "Critique", "erreur", 0
		case pire[m.Nom] != "":
			l.Etat, l.ClasseEtat, l.rang = "Avertissement", "attention", 2
		default:
			l.Etat, l.ClasseEtat, l.rang = "En ligne", "ok", 3
		}
		out = append(out, l)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].rang != out[j].rang {
			return out[i].rang < out[j].rang
		}
		return out[i].Nom < out[j].Nom
	})
	return out
}

// Gravite : état pour le tri et le filtre de la vue d'ensemble (3 critique,
// 2 muette, 1 avertissement, 0 en ligne sans alerte).
func (l ligneParc) Gravite() int { return 3 - l.rang }

var zero = 0

// etincelles : petite courbe CPU des 6 dernières heures pour chaque machine
// (une seule requête pour tout le parc, gardée 60 s).
func (c *Console) etincelles(ctx context.Context, t time.Time) map[string]string {
	// Calcul commun à tous les comptes, réduit ensuite au périmètre de la
	// requête (compte limité, SPEC § 176).
	return filtrerParMachine(ctx, c.etincellesParc(sansPerimetre(ctx), t))
}

func (c *Console) etincellesParc(ctx context.Context, t time.Time) map[string]string {
	c.muEtincelles.Lock()
	defer c.muEtincelles.Unlock()
	if t.Before(c.etincellesExpire) {
		return c.etincellesCache
	}
	out := map[string]string{}
	if c.lecteur != nil {
		fin := t.Truncate(10 * time.Minute)
		courbes, _, err := c.lecteur.PlageParc(ctx, exprCPU6h, fin.Add(-6*time.Hour), fin, 10*time.Minute)
		if lecturePassagere(ctx, err) {
			return out // lecture non faite : pas gardée pour les autres (SPEC § 317)
		}
		if err == nil {
			debut := fin.Add(-6 * time.Hour).UnixMilli()
			for _, cb := range courbes {
				var b strings.Builder
				for i, ts := range cb.T {
					x := float64(ts-debut) / float64(6*time.Hour/time.Millisecond) * 90
					y := 23 - math.Max(0, math.Min(100, cb.V[i]))/100*22
					if i > 0 {
						b.WriteByte(' ')
					}
					fmt.Fprintf(&b, "%.1f,%.1f", x, y)
				}
				out[cb.Etiquettes.Get("instance")] = b.String()
			}
		}
	}
	c.etincellesCache, c.etincellesExpire = out, t.Add(time.Minute)
	return out
}

// --- Recherche rapide (Ctrl+K) ------------------------------------------------------------

// destination : une ligne de la recherche rapide.
type destination struct {
	Titre string `json:"titre"`
	Genre string `json:"genre"` // Page, Machine, Tableau
	Lien  string `json:"lien"`
}

// donneesAller : pages, machines et tableaux où l'on peut aller (lus une
// fois à l'ouverture de la recherche ; le filtrage se fait dans le navigateur).
func (c *Console) donneesAller(q *req) {
	out := []destination{
		{"Vue d'ensemble", "Page", "/"}, {"Machines", "Page", "/machines"}, {"Conteneurs", "Page", "/containers"},
		{"Alertes", "Page", "/alerts"},
		{"Silences et maintenances", "Page", "/mute"}, {"Envois", "Page", "/deliveries"}, {"Logs", "Page", "/logs"}, {"Flux bloqués", "Page", "/blocked-flows"},
		{"Bande passante", "Page", "/bandwidth"},
		{"Tableaux", "Page", "/dashboards"}, {"Règles", "Page", "/rules"}, {"Mon compte", "Page", "/account"}, {"Apparence (thème)", "Page", "/account#apparence"},
		{"Sondes", "Page", "/probes"}, {"Domaines", "Page", "/domains"}, {"Bases de données", "Page", cheminBases}, {"Consommation électrique", "Page", cheminEnergie}, {"Tâches planifiées", "Page", "/tasks"}, {"Applications", "Page", "/applications"}, {"Éléments", "Page", "/items"},
		{"Incidents", "Page", "/incidents"}, {"Événements", "Page", "/events"}, {"Disponibilité", "Page", "/uptime"},
		{"Coupures", "Page", "/outages"}, {"Santé de Mirador", "Page", "/mirador-health"},
	}
	// Réservées aux administrateurs, ou sans rien à montrer : pas proposées
	// (SPEC § 468), comme dans le menu.
	if q.admin() {
		out = append(out, destination{"Cybersécurité", "Page", "/cybersecurity"}, destination{"Chronologie", "Page", "/cybersecurity?vue=chronologie"}, destination{"Attaques en direct", "Page", cheminAttaquesDirect},
			destination{"Alertes sur les logs", "Page", "/logs/alerts"}, destination{"Adresse IP", "Page", "/address"})
		if c.opt.Messagerie != nil && c.opt.Messagerie.Regle() {
			out = append(out, destination{"Messagerie", "Page", cheminMail})
		}
		if c.opt.Pangolin != nil && c.opt.Pangolin.Regle() {
			out = append(out, destination{"Tunnels", "Page", cheminTunnels})
		}
		if c.crowdsecActif() {
			out = append(out, destination{"CrowdSec", "Page", cheminCrowdsec}, destination{"Bannissements CrowdSec", "Page", cheminCrowdsec + "?vue=bannissements"})
		}
	}
	ctx := q.r.Context()
	// Sondes, services, conteneurs (SPEC § 58) : leurs fiches.
	if ss, err := flotte.LireSondes(ctx, c.db); err == nil {
		for _, s := range ss {
			out = append(out, destination{s.Nom, "Sonde", "/probes/" + url.PathEscape(s.Nom)})
		}
	}
	if svcs, err := servicesmetier.Lire(ctx, c.db); err == nil {
		for _, s := range svcs {
			out = append(out, destination{s.Nom, "Application", "/applications/" + url.PathEscape(s.Nom)})
		}
	}
	if c.lecteur != nil {
		if ech, err := c.instantParc(ctx, `max by (instance, name) (node_docker_container_running)`, q.t); err == nil {
			for _, e := range ech {
				m, n := e.Etiquettes.Get("instance"), e.Etiquettes.Get("name")
				if m != "" && n != "" {
					out = append(out, destination{n + " (" + m + ")", "Conteneur", "/containers/" + url.PathEscape(m) + "/" + url.PathEscape(n)})
				}
			}
		}
	}
	// Toutes les pages ouvertes à ce compte (SPEC § 193 : Réglages et ses
	// pages, Modèles, Audit, IPAM… manquaient). Réglages : genre « Réglage »
	// (« IPAM » existe en page et en réglage).
	out = append(out, destination{"Mises à jour système", "Page", "/system-updates"}, destination{"Inventaire", "Page", "/inventory"}, destination{"Disques", "Page", cheminDisques}, destination{"Taille des VM", "Page", cheminTailleVM}, destination{"Connexion Internet", "Page", cheminConnexion}, destination{"Place à récupérer", "Page", cheminPlaceDocker}, destination{"Comparer deux machines", "Page", cheminComparer}, destination{"Échéances", "Page", cheminEcheances}, destination{"Rapport du mois", "Page", cheminRapportParc}, destination{"Mise à l'heure (NTP)", "Page", "/inventory"}, destination{"Mises à jour des agents", "Page", "/updates"},
		destination{"Configuration des agents", "Page", "/settings/agents"},
		destination{"Modèles de surveillance", "Page", "/templates"},
		destination{"Écran mural", "Page", "/wall"},
		destination{"Flux bloqués", "Page", "/blocked-flows"},
		destination{"Réglages", "Page", "/settings"})
	if c.ipamActif(ctx) {
		out = append(out, destination{"IPAM", "Page", "/ipam"})
	}
	olvid := c.olvidActive(ctx)
	for _, s := range sectionsReglages {
		if (s.Cle == "olvid" && !olvid) || (reglagesAdmin[s.Href] && !q.admin()) {
			continue // pages réservées aux administrateurs
		}
		out = append(out, destination{q.T(s.Titre), "Réglage", s.Href})
	}
	if q.admin() {
		out = append(out, destination{"Dossier de reprise", "Page", cheminReprise})
		out = append(out, destination{q.T("Ajouter une machine"), "Action", "/machines/add"})
		if r := c.interfaceCourante.Load(); r != nil && r.Explorer {
			out = append(out, destination{"Explorer", "Page", "/explorer"})
		}
		if c.crowdsecActif() { // onglet de Cybersécurité (SPEC § 584)
			out = append(out, destination{"CrowdSec", "Page", cheminCrowdsec})
		}
	}
	// Règles d'alerte, par leur libellé (« Agent muet ») : le nom technique
	// est cherché aussi (il est dans le lien, ajouté au texte cherché).
	if rs, err := alertes.ListerRegles(ctx, c.db); err == nil {
		for _, r := range rs {
			titre := q.T(libelleRegle(r.Nom))
			if titre != r.Nom {
				titre += " · " + r.Nom
			}
			out = append(out, destination{titre, "Règle", "/rules/edit/" + url.PathEscape(r.Nom)})
		}
	}
	if ms, err := c.machines(ctx); err == nil {
		for _, m := range ms {
			if m.Statut == "approuvee" {
				out = append(out, destination{m.Nom, "Machine", "/machines/" + url.PathEscape(m.Nom)})
				if q.admin() {
					out = append(out, destination{q.Tf("Mettre %s en maintenance…", m.Nom), "Action",
						"/mute?maintenance=" + url.QueryEscape("machine:"+m.Nom) + "#maintenance"})
				}
			}
		}
	}
	for _, t := range c.listeTableaux() {
		titre := t.Titre
		if c.origineTableau(t.Nom) != OriginePerso {
			titre = q.T(titre) // tableau livré : titre traduit ; jamais celui d'un tableau perso
		}
		out = append(out, destination{titre, "Tableau", "/dashboards/" + url.PathEscape(t.Nom)})
	}
	// Titres des pages dans la langue de l'interface (SPEC § 159) ; le genre
	// reste tel quel (le script s'en sert pour ranger les lignes).
	for i := range out {
		if out[i].Genre == "Page" {
			out[i].Titre = q.T(out[i].Titre)
		}
	}
	q.w.Header().Set("Content-Type", "application/json; charset=utf-8")
	q.w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(q.w).Encode(out)
}
