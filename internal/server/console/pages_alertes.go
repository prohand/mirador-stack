// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/cyber"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/notif"
)

func (c *Console) routesAlertes() {
	m := c.mux
	m.HandleFunc("GET /alerts", c.limite(c.pageAlertes))
	m.HandleFunc("GET /fragments/alerts", c.limite(c.fragmentAlertes))
	m.HandleFunc("GET /alerts/{id}", c.limite(c.pageAlerte))
	m.HandleFunc("POST /alerts/group", c.admin(c.postAlertesGroupe)) // actions de groupe (SPEC § 141)
	m.HandleFunc("POST /alerts/{id}", c.admin(c.postAlerte))
	m.HandleFunc("GET /mute", c.lecture(c.pageSourdine))
	m.HandleFunc("POST /mute", c.admin(c.postSourdine))
	m.HandleFunc("GET /mute/preview", c.admin(c.apercuSourdine)) // aperçu de la cible (SPEC § 215)
	m.HandleFunc("GET /deliveries", c.lecture(c.pageEnvois))
	m.HandleFunc("GET /deliveries/{id}", c.lecture(c.pageEnvoi)) // texte d'un envoi (SPEC § 182)
	m.HandleFunc("GET /outages", c.lecture(c.pageCoupures))
	m.HandleFunc("GET /uptime", c.lecture(c.pageDisponibilite))
	m.HandleFunc("GET /events", c.lecture(c.pageEvenements))
	m.HandleFunc("GET /incidents", c.lecture(c.pageIncidents))
	m.HandleFunc("GET /incidents/{id}", c.lecture(c.pageIncident))
	m.HandleFunc("POST /incidents/{id}", c.admin(c.postNoteIncident))
	m.HandleFunc("POST /uptime", c.admin(c.postDisponibilite))
	c.routesRegles()
}

// --- Alertes en cours et historique -------------------------------------------------

type ligneHistorique struct {
	alertes.Alerte
	Machine string
	// ValeurTexte : valeur max avec son unité (« 92,3 % », « 1,8 Go ») ;
	// vide pour une règle oui/non (service en échec…), dont la valeur
	// (0 ou 1) ne dit rien (SPEC § 192).
	ValeurTexte string
}

type donneesAlertes struct {
	EnCours    []resumeAlerte
	Vue        donneesEnCours // bloc « en cours » (SPEC § 28)
	Frise      donneesFrise   // frise et règles bruyantes (SPEC § 28)
	Historique []ligneHistorique
	Filtre     alertes.Filtre
	Suivant    int64
	// Precedent : lien « ← Plus récentes » (numéro à partir duquel lire
	// vers le haut), 0 : déjà les plus récentes (SPEC § 182).
	Precedent int64
	// Requete : filtres, vue et période de la frise (liens de pagination) ;
	// RequeteFiltres : les filtres seuls (liens 24 h / 7 jours de la
	// frise, qui posent eux-mêmes vue et période). SPEC § 182 (revue de
	// l'interface du 10/12) : ces liens perdaient les filtres.
	Requete        template.URL // voir donneesLogs.Requete
	RequeteFiltres template.URL
	FiltreSur      filtreSur
	SurJours       int // « 7 jours » d'une règle, gardé par les filtres
	// HistoriqueOuvert : liste des alertes passées ouverte d'office (filtre
	// ou page suivante demandés) ; sinon repliée, SPEC § 192 (sur
	// téléphone, elle faisait de la page une trentaine d'écrans).
	HistoriqueOuvert bool
	// HistoireOuverte : bloc « Historique et alertes passées » ouvert
	// d'office (liste filtrée, ou période 24 h / 7 jours choisie) ; sinon
	// replié, l'état choisi étant retenu par le navigateur (SPEC § 269).
	HistoireOuverte bool
}

// filtreSur : page filtrée depuis une fiche (bandeau « Filtré sur … »).
type filtreSur struct{ Texte, ToutVoir string }

func (c *Console) pageAlertes(q *req) {
	v := q.r.URL.Query()
	f := alertes.Filtre{Regle: v.Get("regle"), Machine: nomActuel(c.anciensNoms(), v.Get("machine")), Gravite: v.Get("gravite"), Limite: 100,
		Sonde: v.Get("sonde"), Application: v.Get("application"), Conteneur: v.Get("conteneur")}
	// Chiffre « 7 jours » de la page Règles (SPEC § 564) : la liste ouverte
	// montre les mêmes alertes.
	jours := 0
	if v.Get("jours") == strconv.Itoa(joursSemaine) && f.Regle != "" {
		jours, f.Depuis = joursSemaine, q.t.AddDate(0, 0, -joursSemaine)
	}
	f.Avant, _ = strconv.ParseInt(v.Get("avant"), 10, 64)
	if f.Avant <= 0 { // « ← Plus récentes » (SPEC § 182)
		f.Apres, _ = strconv.ParseInt(v.Get("apres"), 10, 64)
	}
	if p := perimetreDe(q.r.Context()); p != nil { // compte limité (SPEC § 176)
		f.Machines, f.Coupures = p.nomsHistorique(), p.coupuresVues()
		if f.Machine != "" && !p.voit(f.Machine) {
			f.Machines = []string{}
		}
	}
	// Gravité : filtre aussi les alertes en cours (tuiles Critiques,
	// Avertissements, Infos, SPEC § 182).
	d := donneesAlertes{Vue: c.enCoursVueG(q.r.Context(), q.l, c.vueRetenue(q, auth.VueAlertes, v.Get("vue")), f.Gravite, q.t), Frise: c.frise(q.r.Context(), q.l, v.Get("hp"), q.t), Filtre: f, SurJours: jours}
	lu := f
	if f.Machine != "" && (f.Machines == nil || len(f.Machines) > 0) {
		lu.Machine, lu.Machines = "", c.nomsDe(f.Machine) // avec ses anciens noms (§ 285)
	}
	hs, err := alertes.HistoriqueFiltre(q.r.Context(), c.db, lu)
	if err != nil {
		c.flash(q, "", err.Error())
	}
	exprs := map[string]string{}
	if len(hs) > 0 {
		if rs, err := alertes.ListerRegles(q.r.Context(), c.db); err == nil {
			for _, r := range rs {
				exprs[r.Nom] = r.Expr
			}
		}
	}
	for _, a := range hs {
		l := ligneHistorique{Alerte: a, Machine: a.Machine()}
		if e, connue := exprs[a.Regle]; !connue || !regleOuiNon(e) {
			l.ValeurTexte = valeurAvecUnite(a.ValeurMax, uniteHistorique(e))
		}
		d.Historique = append(d.Historique, l)
	}
	if len(hs) > 0 {
		// Plus anciennes : page pleine, ou page lue « vers le haut » (il
		// reste au moins celles d'avant). Plus récentes : page lue « vers
		// le bas », ou page pleine lue « vers le haut ».
		if len(hs) == f.Limite || f.Apres > 0 {
			d.Suivant = hs[len(hs)-1].ID
		}
		if f.Avant > 0 || (f.Apres > 0 && len(hs) == f.Limite) {
			d.Precedent = hs[0].ID
		}
	}
	qs := url.Values{}
	for k, x := range map[string]string{"regle": f.Regle, "machine": f.Machine, "gravite": f.Gravite,
		"sonde": f.Sonde, "application": f.Application, "conteneur": f.Conteneur} {
		if x != "" {
			qs.Set(k, x)
		}
	}
	if f.Regle != "" && jours > 0 {
		qs.Set("jours", strconv.Itoa(jours))
	}
	d.RequeteFiltres = template.URL(qs.Encode()) // #nosec G203 -- url.Values.Encode : tout est encodé
	// La gravité seule filtre aussi les tuiles du haut : elle n'ouvre pas la liste.
	d.HistoriqueOuvert = f.Regle != "" || f.Machine != "" || f.Sonde != "" || f.Application != "" || f.Conteneur != "" ||
		f.Avant > 0 || f.Apres > 0
	d.HistoireOuverte = d.HistoriqueOuvert || v.Get("hp") != ""
	qs.Set("vue", d.Vue.Vue)
	qs.Set("hp", d.Frise.Periode)
	d.Requete = template.URL(qs.Encode()) // #nosec G203 -- url.Values.Encode : tout est encodé
	switch {
	case jours > 0:
		d.FiltreSur = filtreSur{q.Tf("la règle « %s », sur %d jours", q.T(libelleRegle(f.Regle)), jours), "/alerts?regle=" + url.QueryEscape(f.Regle) + "#liste-historique"}
	case f.Sonde != "":
		d.FiltreSur = filtreSur{q.Tf("la sonde « %s »", f.Sonde), "/alerts"}
	case f.Application != "":
		d.FiltreSur = filtreSur{q.Tf("l'application « %s »", f.Application), "/alerts"}
	case f.Conteneur != "":
		d.FiltreSur = filtreSur{q.Tf("le conteneur « %s »", f.Conteneur), "/alerts"}
	}
	c.rendre(q, "alertes", "Alertes", "alertes", d)
}

// etiquette : nom brut (alertname…), valeur, et nom en clair (« Règle »),
// vide si le nom n'est pas connu (SPEC § 224.10).
type etiquette struct{ Nom, Valeur, Libelle string }

// libellesEtiquettes : noms en clair des étiquettes courantes ; les autres
// gardent leur nom brut.
var libellesEtiquettes = map[string]string{
	"alertname": "Règle", "instance": "Machine", "host": "Machine", "severity": "Gravité",
	"job": "Collecte", "source": "Source", "site": "Site", "env": "Environnement", "sonde": "Sonde", "cible": "Cible",
	"unit": "Service systemd", "name": "Conteneur", "container": "Conteneur", "mountpoint": "Point de montage",
	"device": "Périphérique", "service": "Application", "mesure": "Mesure", "via": "Collecté par",
	"adresse": "Adresse", "id": "Identifiant", "nom": "Nom", "type": "Type", "tache": "Tâche",
	// Webhooks entrants (SPEC § 256).
	"cle": "Identifiant", "titre": "Titre", "webhook": "Webhook",
}

func libelleEtiquette(nom string) string { return libellesEtiquettes[nom] }

type donneesAlerte struct {
	Type      *cyber.TypeAttaque // à quoi elle ressemble (SPEC § 514) ; nil : à rien
	A         alertes.Alerte
	Procedure string // « Que faire ? » de la règle, montré replié (demande du 27/11)
	// LienRegle : page de la règle, ou du modèle qui la gère (ModeleRegle :
	// son titre) ; vide si la règle a été supprimée ou renommée depuis
	// l'alerte (SPEC § 182, revue de l'interface du 10/12 : le lien menait
	// à une page 404).
	LienRegle, ModeleRegle string
	// LienSauf : « Ne plus alerter pour cette machine » (SPEC § 202), vide
	// sans étiquette instance.
	LienSauf  string
	Regler    *reglageAlerte // menu « Régler » (SPEC § 585)
	Jours     int            // ouverte depuis 7 jours ou plus (SPEC § 281), 0 sinon
	SSHConnue bool           // bouton « C'est moi » (connexion SSH, 27/11)
	Chrono    string         // alerte de sécurité : chronologie de la machine (SPEC § 352)
	// LiensWeb : alerte du trafic web : pages déjà filtrées (SPEC § 219.17).
	LiensWeb   [][2]string // libellé, adresse
	Logs       *logsAlerte // lignes de log qui l'ont déclenchée (SPEC § 425)
	LienPlace  string      // disque plein : ce qui le remplit (SPEC § 519)
	Requetes   *requetesAlerte
	Machine    string
	Etiquettes []etiquette
	Sourdine   string
	// CauseRegroupee : conteneurs en boucle à cause de cette panne (SPEC § 220).
	CauseRegroupee string
	EnCours        bool
	Selecteur      string        // pour le silence en un clic
	Courbe         template.HTML // valeur suivie sur 24 h et seuil (SPEC § 28)
	CourbeJSON     string        // la même pour graphes.js (axes, survol, seuil)
	Absente        string        // données absentes depuis (SPEC § 46), vide sinon
	Incident       *incident     // incident dont l'alerte fait partie (SPEC § 54)
	// Cause probable (SPEC § 98) : processus les plus gourmands au début de
	// l'alerte (relevé de l'agent chaque minute) ; CauseQuoi : « CPU » ou « mémoire ».
	Cause     []processusCause
	CauseQuoi string
	CauseLe   time.Time
	// Conteneur : nom du conteneur dont parle l'alerte (titre) ; MemConteneur :
	// sa mémoire et sa limite, à la place des processus (SPEC § 333).
	Conteneur    string
	MemConteneur *memoireConteneur
	// VuToutDeSuite : pannes vues par l'agent autour du début (SPEC § 98) ;
	// TextesVus : leur texte, dans la langue de la page.
	// ChangementsAvant : changements de la machine dans les 24 h avant le
	// début (SPEC § 189).
	ChangementsAvant []ligneChangement
	VuToutDeSuite    []flotte.Panne
	TextesVus        []string
	// « Vérifier maintenant » (SPEC § 127) : alerte d'une machine à agent,
	// en cours ou fermée depuis moins de 10 min (résultat d'une vérification).
	Verif    *vueVerif
	Resultat *resultatVerification
	// ExclureVM : alerte « VM sans sauvegarde planifiée » : bouton « Ne pas
	// surveiller » (retour du 25/11).
	ExclureVM *vmSansSauvegarde
	// OuiNon : règle qui dit seulement oui ou non (SPEC § 192) : pas de
	// valeurs « 0 / 0 / 0 » ni de courbe 0/1, mais une frise des 24 h
	// (SPEC § 224.10). Unite : unité sûre de la valeur, sinon vide.
	OuiNon bool
	Unite  string
	// Raison : raison précise (sonde en échec : « délai dépassé »), lue
	// dans les mesures (SPEC § 224.9) ; vide sinon.
	Raison string
	Frise  donneesFrise
	// Prochain : prochain contrôle de la règle, ici en clair (sur la page
	// Alertes il n'apparaît qu'au survol, et pas sur téléphone).
	Prochain *prochainControle
	// Evenement : alerte d'un événement passé (SPEC § 606), sinon nil.
	Evenement *evenementPasse
	// NotesMachine : notes libres de la machine de l'alerte (SPEC § 248.1),
	// montrées repliées sous « Que faire ? ».
	NotesMachine string
}

// valeurAlerte : une valeur de la mesure et son moment (« au début »).
type valeurAlerte struct{ Quand, Valeur string }

// Valeurs : valeurs utiles de la mesure (SPEC § 567). Une seule si elle n'a
// pas bougé ; la plus haute seulement si elle diffère des deux autres.
func (d donneesAlerte) Valeurs() []valeurAlerte {
	if d.OuiNon {
		return nil
	}
	n := valeurCourte // « 12,3 k », jamais « 1.234e+04 »
	debut, haut, fin := n(d.A.ValeurDebut), n(d.A.ValeurMax), n(d.A.Valeur)
	if debut == haut && haut == fin {
		return []valeurAlerte{{"", fin}}
	}
	l := []valeurAlerte{{"au début", debut}}
	if haut != debut && haut != fin {
		l = append(l, valeurAlerte{"plus haut", haut})
	}
	quand := "à la fin"
	if d.EnCours {
		quand = "maintenant"
	}
	return append(l, valeurAlerte{quand, fin})
}

type processusCause struct{ Nom, Groupe, Valeur string }

func (c *Console) pageAlerte(q *req) {
	id, _ := strconv.ParseInt(q.r.PathValue("id"), 10, 64)
	a, err := alertes.LireAlerte(q.r.Context(), c.db, id)
	if err != nil || !perimetreDe(q.r.Context()).voitAlerte(&a) {
		c.rendreCode(q, http.StatusNotFound, "introuvable", "Alerte introuvable", "alertes", nil)
		return
	}
	d := donneesAlerte{A: a, Machine: a.Machine(), EnCours: a.Etat != "resolue", Selecteur: selecteurSilence(&a)}
	if j := joursOuverte(a.Debut, q.t); a.Etat == "active" && j >= joursAlerteLongue {
		d.Jours = j
	}
	d.SSHConnue = regleSSH(a.Regle) && a.Etiquettes.Get("adresse") != ""
	if q.admin() && d.Machine != "" && slices.ContainsFunc(alertes.ReglesMirador(), func(r alertes.Regle) bool { return r.Nom == a.Regle && r.Groupe == "securite" }) {
		d.Chrono = lienChrono(d.Machine, "")
	}
	d.Requetes = c.requetesDe(q.r.Context(), &a, q.t)
	d.LienPlace = c.lienPlace(q.r.Context(), a.Regle, d.Machine, q.t)
	if c.traficWebActif() {
		d.LiensWeb = liensAlerteWeb(q, a.Regle, a.Etiquettes)
	}
	// Compte limité (SPEC § 176) : l'incident seulement si toutes ses
	// alertes sont dans le périmètre (revue du 17/12 : son titre nommait une
	// machine, une sonde ou un service hors périmètre).
	if inc := c.incidentPar(q.r.Context(), a.ID, q.t); inc != nil && len(inc.Alertes) > 1 && perimetreDe(q.r.Context()).voitIncident(inc) {
		inc.traduire(q.l)
		d.Incident = inc
	}
	if d.EnCours && c.opt.Alertes != nil { // état tenu par le moteur, pas en base
		for _, x := range c.opt.Alertes.EnCours() {
			if x.ID == a.ID && !x.AbsenteDepuis.IsZero() {
				d.Absente = q.Tf("%s (dernières données le %s)", q.V(dureeLisible(c.maintenant().Sub(x.AbsenteDepuis))), x.AbsenteDepuis.In(fuseau.Load()).Format("02/01 15:04"))
			}
		}
	}
	exprRegle := ""
	if rs, err := alertes.ListerRegles(q.r.Context(), c.db); err == nil {
		for _, r := range rs {
			if r.Nom == a.Regle {
				d.Procedure = r.Procedure // « Que faire ? » (demande du 27/11)
				d.OuiNon, d.Unite = regleOuiNon(r.Expr), uniteHistorique(r.Expr)
				d.LienRegle = "/rules/edit/" + url.PathEscape(r.Nom)
				if inst := a.Etiquettes.Get("instance"); inst != "" {
					d.LienSauf = "/rules/except/" + url.PathEscape(r.Nom) + "?ajouter=" + url.QueryEscape(inst)
				}
				if m, lien := modeleDeRegle(r); m != nil {
					d.LienRegle, d.ModeleRegle = lien, m.Titre
				}
				if q.admin() && d.EnCours {
					d.Regler = c.reglageDeAlerte(q.r.Context(), &a, r)
				}
				if c.lecteur != nil {
					fin := q.t
					if !d.EnCours && !a.Fin.IsZero() {
						fin = a.Fin.Add(2 * time.Hour)
					}
					exprRegle = r.Expr
					// Repères de la machine sur la courbe : alertes, redémarrages,
					// changements (SPEC § 189).
					var an *annotationsCourbe
					if d.Machine != "" {
						an = c.annotationsMachineL(q.r.Context(), d.Machine, fin.Add(-24*time.Hour), fin, q.l)
					}
					if d.OuiNon { // frise « en alerte / normal » au lieu d'une courbe 0/1
						d.Frise = c.friseAlerte(q.r.Context(), q.l, &a, fin)
					} else {
						d.CourbeJSON = c.courbeAlerteJSON(q.r.Context(), r.Expr, q.T(libelleRegle(a.Regle)), a.Etiquettes, fin, 24*time.Hour, an)
						if d.CourbeJSON == "" { // repli : simple trait
							d.Courbe = c.courbeAlerteL(q.r.Context(), q.l, r.Expr, a.Etiquettes, a.Gravite, fin, 24*time.Hour, 720, 160)
						}
					}
				}
			}
		}
	}
	if c.lecteur != nil && d.EnCours {
		d.Raison = c.lecteur.RaisonAlerte(q.r.Context(), &a, q.t)
	}
	if c.lecteur != nil { // l'expression de la règle, et son nom (règle supprimée depuis)
		expr := exprRegle + " " + a.Regle
		if ct := conteneurDeLAlerte(a.Etiquettes, expr); ct != nil {
			d.Conteneur = ct.nom
			if regleMemoire(expr) {
				d.MemConteneur = c.memoireDuConteneur(q.r.Context(), d.Machine, *ct, a.Debut, d.EnCours, q.t)
			}
		}
		// Mémoire d'un conteneur, rapportée à sa propre limite : les plus gros
		// processus de toute la machine n'y sont pour rien (SPEC § 333).
		if d.Conteneur == "" || !regleMemoire(expr) {
			d.Cause, d.CauseQuoi, d.CauseLe = c.causeProbable(q.r.Context(), d.Machine, expr, a.Debut)
		}
	}
	d.Logs = c.logsDeLAlerte(q.r.Context(), &a, d.Conteneur, q.t)
	if d.Machine != "" && !a.Debut.IsZero() {
		d.ChangementsAvant = c.changementsAvantAlerte(q.r.Context(), d.Machine, a.Debut, q.l)
		d.VuToutDeSuite, _ = flotte.ListerPannes(q.r.Context(), c.db, d.Machine, a.Debut.Add(-10*time.Minute), a.Debut.Add(10*time.Minute), 5)
		for _, p := range d.VuToutDeSuite {
			d.TextesVus = append(d.TextesVus, textePanneL(q.l, p))
		}
	}
	if d.Machine != "" {
		if ms, err := c.machines(q.r.Context()); err == nil {
			for _, m := range ms {
				if m.Nom == d.Machine {
					d.Verif = c.verifMachineL(m, q.t, q.l)
					if n, err := flotte.LireNotes(q.r.Context(), c.db, m.ID); err == nil {
						d.NotesMachine = n.Texte
					}
				}
			}
		}
		if d.Verif != nil && !d.EnCours && d.Verif.Etat == "" {
			d.Verif = nil // alerte terminée, sans vérification récente : rien à proposer
		}
		d.Resultat = resultatAlerteL(q.l, d.Verif, d.EnCours, a.Resume)
	}
	alertes.EtiquettesMontrees(a.Etiquettes).Range(func(l labels.Label) { // sans secret (SPEC § 304)
		if l.Name == "gravite" && a.Etiquettes.Get("severity") != "" {
			return // webhook entrant, tâche : déjà montrée en clair (« Gravité »)
		}
		if l.Name == "collecteur" && !perimetreDe(q.r.Context()).voit(l.Value) {
			return // hors du périmètre du compte (SPEC § 316)
		}
		d.Etiquettes = append(d.Etiquettes, etiquette{Nom: l.Name, Valeur: l.Value, Libelle: libelleEtiquette(l.Name)})
	})
	if d.EnCours {
		d.Prochain = c.prochainDe(a.Regle, q.t)
		d.Evenement = c.evenementsPasses(q.r.Context(), q.l, []alertes.Alerte{a}, q.t)[a.ID]
	}
	d.Type = typeAttaque(cyber.TypeDeRegle(a.Regle, a.Etiquettes.Get)) // SPEC § 514
	if a.Regle == "VMSansSauvegarde" && a.Etiquettes.Get("instance") != "" && a.Etiquettes.Get("id") != "" {
		d.ExclureVM = &vmSansSauvegarde{Machine: a.Etiquettes.Get("instance"), ID: a.Etiquettes.Get("id"),
			Type: a.Etiquettes.Get("type"), Nom: a.Etiquettes.Get("nom")}
	}
	if c.opt.Aiguilleur != nil && d.EnCours {
		for _, e := range c.opt.Alertes.EnCours() {
			if e.ID == a.ID {
				p := perimetreDe(q.r.Context())
				d.Sourdine = p.sourdinePermise(c.opt.Aiguilleur.RaisonSourdine(&e))
				d.CauseRegroupee = p.causePermise(c.opt.Aiguilleur.CauseRegroupee(&e, q.l))
			}
		}
	}
	c.rendre(q, "alerte", libelleRegle(a.Regle), "alertes", d)
}

// selecteurSilence : règle + machine (ou toutes les étiquettes utiles).
func selecteurSilence(a *alertes.Alerte) string { return notif.SelecteurAlerte(a) }

// echapperPromQL : valeur dans une chaîne PromQL entre guillemets.
func echapperPromQL(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s)
}

func (c *Console) postAlerte(q *req) {
	id, _ := strconv.ParseInt(q.r.PathValue("id"), 10, 64)
	vers := "/alerts/" + strconv.FormatInt(id, 10)
	ctx := q.r.Context()
	var err error
	ok := "fait"
	switch q.r.PostFormValue("action") {
	case "ssh_connue":
		// « C'est moi » (demande du 27/11) : l'adresse vient de l'alerte,
		// pas du formulaire.
		// Code 2FA (ou mode administration ouvert) : une session volée ne
		// doit pas pouvoir rendre son adresse « connue ». L'ajout à la main
		// depuis Réglages › Sécurité (plage libre) redemande toujours le
		// code (revue du 28/11) ; ici l'adresse vient de l'alerte.
		if err = c.verifierCode(q); err != nil {
			break
		}
		var a alertes.Alerte
		if a, err = alertes.LireAlerte(ctx, c.db, id); err == nil {
			adr := a.Etiquettes.Get("adresse")
			if !regleSSH(a.Regle) || adr == "" {
				err = errors.New("pas une alerte de connexion SSH")
			} else {
				// Toutes les machines, ou seulement celle de l'alerte (retour du 27/11).
				machine, ou := "", "toutes les machines"
				if q.r.PostFormValue("portee") == "machine" {
					machine = a.Etiquettes.Get("instance")
					ou = machine
				}
				if _, err = flotte.AjouterSSHConnue(ctx, c.db, adr, machine, "C'est moi (alerte)", q.qui(), q.t); err == nil {
					_ = Auditer(ctx, c.db, q.qui(), "ssh_adresse_connue", adr+" ("+ou+")", "", "", q.ip.String(), q.t)
					ok = adr + " est maintenant connue (" + ou + ") : l'alerte se ferme dans les cinq minutes. Liste : Réglages › Sécurité"
				}
			}
		}
	case "reconnu":
		// « C'est moi » sur un compte, des droits, un fichier ou une tâche
		// (SPEC § 606). Pas de code : comme un silence court, cela ne cache
		// que cette alerte-là, le nom reste écrit, et le même changement fait
		// plus tard alerte de nouveau.
		var n int
		if n, err = c.fermerEvenements(q, []int64{id}, "C'est moi"); err == nil && n == 0 {
			err = errors.New("alerte déjà fermée, ou qui ne parle pas d'un événement passé")
		}
		ok = "alerte fermée : si cela se reproduit, une nouvelle alerte partira"
	case "acquitter":
		// Durée de la prise en charge (SPEC § 30) : 4 h par défaut, 24 h, ou
		// jusqu'à la fin de l'alerte ; ensuite, rappel si elle dure.
		var jusqua time.Time
		switch q.r.PostFormValue("duree_ack") {
		case "fin":
			ok = "alerte prise en charge jusqu'à sa fin : plus de rappel (la fin sera annoncée)"
		case "24h":
			jusqua = q.t.Add(24 * time.Hour)
		default:
			jusqua = q.t.Add(notif.DureeAcquittement)
		}
		if !jusqua.IsZero() {
			ok = "alerte prise en charge jusqu'à " + heureCourte(jusqua.Unix(), q.t) + " : ensuite, rappel si elle dure"
		}
		// Heure dans le fuseau de l'interface : c'est elle que la ligne
		// d'audit écrit (relecture du 21/11 : l'audit l'écrivait en UTC).
		if !jusqua.IsZero() {
			jusqua = jusqua.In(fuseau.Load())
		}
		err = notif.Acquitter(ctx, c.db, id, q.qui(), strings.TrimSpace(q.r.PostFormValue("commentaire")), jusqua, q.t)
	case "reprendre":
		err = notif.Reprendre(ctx, c.db, id, q.qui(), q.t)
		ok = "alerte de nouveau à traiter"
	case "regler":
		ok, err = c.reglerAlerte(q, id)
	case "silence":
		var a alertes.Alerte
		if a, err = alertes.LireAlerte(ctx, c.db, id); err == nil {
			var d alertes.Duree
			if d, err = alertes.LireDuree(q.r.PostFormValue("duree")); err == nil && time.Duration(d) > silenceSansCode {
				err = c.verifierCode(q) // silence long : comme sur la page « Silences »
			}
			if err == nil {
				_, err = notif.AjouterSilence(ctx, c.db, selecteurSilence(&a), q.t, time.Duration(d), q.qui(),
					strings.TrimSpace(q.r.PostFormValue("commentaire")), q.t)
				ok = "silence posé pour " + d.String()
			}
		}
	default:
		err = errors.New("action inconnue")
	}
	if r := q.r.PostFormValue("retour"); r != "" {
		vers = retourLocal(r)
	}
	c.retour(q, vers, err, ok)
}

// --- Sourdine : silences, maintenances, inhibitions, dépendances ---------------------

type donneesSourdine struct {
	// Formulaires, vides ou préremplis (modifier, depuis une alerte, Ctrl+K :
	// SPEC § 58 et § 215).
	FS           formSilence
	FM           formMaintenance
	FI           formInhibition
	FD           formDependance
	Modif        string        // élément en cours de modification (« silence:12 »)
	Regles       []regleNommee // listes du mode simple de la cible
	Silences     []ligneSilence
	Maintenances []ligneMaintenance
	Inhibitions  []ligneInhibition
	Dependances  []ligneDependance
	Jours        []string
	JoursMois    []int
	// ReglesPanne : règles qui veulent dire « machine en panne » (réglage
	// des notifications, modifié ici depuis le 16/11, SPEC § 38).
	ReglesPanne []string
	// ReglesCourant : règles qui veulent dire « onduleur sur batterie » (SPEC § 436).
	ReglesCourant []string
	// ReglesAbsentes : noms des deux listes sans règle ici (SPEC § 569).
	ReglesAbsentes []string
	// DepConteneurs : texte des dépendances des conteneurs (SPEC § 220) ;
	// ComposeLus : conteneurs dont les dépendances Compose sont connues.
	DepConteneurs string
	ComposeLus    int
	// Cal : calendrier du mois (SPEC § 248.5).
	Cal calendrier
}

func (c *Console) pageSourdine(q *req) {
	ctx := q.r.Context()
	var d donneesSourdine
	d.FS, d.FM, d.FI, d.FD = formulairesNeufs()
	var e [7]error
	var sils []notif.Silence
	sils, e[0] = notif.ListerSilences(ctx, c.db, false, q.t)
	for _, x := range sils {
		d.Silences = append(d.Silences, ligneSilence{x, lireCibleClaire(x.Selecteur)})
	}
	var mts []notif.Maintenance
	mts, e[1] = notif.ListerMaintenances(ctx, c.db)
	for _, m := range mts {
		d.Maintenances = append(d.Maintenances, decrireMaintenanceL(q.l, m, q.t))
	}
	d.Cal = calendrierL(q.l, q.r.URL.Query().Get("mois"), sils, mts, q.t)
	var inhibs []notif.Inhibition
	inhibs, e[2] = notif.ListerInhibitions(ctx, c.db)
	for _, x := range inhibs {
		p, _ := inhibitionClaire(q.l, x.Source, x.Cible, x.Egales)
		d.Inhibitions = append(d.Inhibitions, ligneInhibition{x, p})
	}
	var deps []notif.Dependance
	deps, e[3] = notif.ListerDependances(ctx, c.db)
	for _, x := range deps {
		d.Dependances = append(d.Dependances, ligneDependance{x, lireCibleClaire(x.Enfant)})
	}
	var rs []alertes.Regle
	rs, e[5] = alertes.ListerRegles(ctx, c.db)
	var regles []string
	for _, r := range rs {
		regles = append(regles, r.Nom)
	}
	if q.admin() {
		e[6] = c.preremplir(ctx, &d, q.r.URL.Query().Get, q.t)
		// Règle d'une cible relue mais disparue depuis : gardée dans la
		// liste (sinon elle serait perdue en enregistrant).
		for _, r := range []string{d.FS.Simple.Regle, d.FM.Simple.Regle, d.FI.Simple.Source, d.FI.Simple.Regle} {
			if r != "" && !slices.Contains(regles, r) {
				regles = append(regles, r)
			}
		}
		// Machines choisies : puces du sélecteur (SPEC § 216).
		d.FS.Puces, d.FM.Puces = c.puces(q, d.FS.Simple.Machines), c.puces(q, d.FM.Simple.Machines)
		// Dépendance relue : enfant en puces s'il s'y écrit (machines,
		// site, groupe), sinon dans le champ avancé.
		if s, ok := decomposerCible(d.FD.Enfant); ok && s.Regle == "" && s.EtqNom == "" && s.EtqValeur == "" {
			d.FD.PucesEnfant, d.FD.Enfant = c.puces(q, s.Machines), ""
		}
		if d.FD.Parent != "" {
			d.FD.PucesParent = c.puces(q, []string{d.FD.Parent})
		}
	}
	d.Regles = nommerRegles(q.l, regles)
	d.Jours = []string{"lun", "mar", "mer", "jeu", "ven", "sam", "dim"}
	for j := 1; j <= 31; j++ {
		d.JoursMois = append(d.JoursMois, j)
	}
	if rn, err := notif.LireReglages(ctx, c.db); err == nil {
		d.ReglesPanne, d.ReglesCourant = rn.ReglesPanne, rn.Courantes()
		d.ReglesAbsentes = reglesAbsentes(regles, append(slices.Clone(d.ReglesPanne), d.ReglesCourant...))
	}
	d.DepConteneurs, _, e[4] = notif.LireDepConteneurs(ctx, c.db)
	if ech, err := c.instant(ctx, `count(last_over_time(node_docker_container_compose_info[10m]))`, q.t); err == nil && len(ech) > 0 {
		d.ComposeLus = int(ech[0].Valeur)
	}
	if err := errors.Join(e[:]...); err != nil {
		c.flash(q, "", err.Error())
	}
	c.rendre(q, "sourdine", "Silences et maintenances", "alertes", d)
}

// ligneMaintenance : une maintenance avec son texte et sa prochaine fenêtre
// (SPEC § 81).
type ligneMaintenance struct {
	notif.Maintenance
	Quoi      cibleClaire
	Quand     string // « chaque dim à 03:00 pendant 2h » ou « 20/11 03:00 → 05:00 »
	Prochaine string // « dim 23/11 03:00 → 04:00 » (récurrente, à venir)
	EnCours   string // « jusqu'à dim 23/11 04:00 »
	Finie     bool
	// Modifiable : le formulaire sait la réécrire (SPEC § 215).
	Modifiable bool
}

// decrireMaintenanceL : dans la langue de la page (SPEC § 159).
func decrireMaintenanceL(lg i18n.Langue, m notif.Maintenance, t time.Time) ligneMaintenance {
	loc := fuseau.Load()
	l := ligneMaintenance{Maintenance: m, Quoi: lireCibleClaire(m.Cible), Modifiable: maintenanceModifiable(m)}
	debut, fin := m.Debut, m.Fin
	if m.Recurrence != nil {
		l.Quand = i18n.Message(lg, m.Recurrence.Texte())
		debut, fin = m.Recurrence.Prochaine(t)
	} else {
		l.Quand = m.Debut.In(loc).Format("02/01 15:04") + " → " + m.Fin.In(loc).Format("02/01 15:04")
	}
	switch {
	case debut.IsZero() || !fin.After(t):
		l.Finie = true
	case !t.Before(debut):
		l.EnCours = i18n.Tf(lg, "jusqu'à %s", joursL(lg, fin.In(loc).Format("Mon 02/01 15:04")))
	case m.Recurrence != nil:
		l.Prochaine = joursL(lg, debut.In(loc).Format("Mon 02/01 15:04")) + " → " + fin.In(loc).Format("15:04")
		if fin.Sub(debut) >= 24*time.Hour || fin.In(loc).Day() != debut.In(loc).Day() {
			l.Prochaine = joursL(lg, debut.In(loc).Format("Mon 02/01 15:04")) + " → " + joursL(lg, fin.In(loc).Format("Mon 02/01 15:04"))
		}
	}
	return l
}

// lireMaintenance : formulaire « Nouvelle maintenance » (SPEC § 81) :
// une seule fois (début + durée), ou chaque jour / semaine / mois de
// « de » à « à » (« à » plus tôt que « de » : le lendemain).
func lireMaintenance(f func(string) string, jours []string, t time.Time) (debut time.Time, d time.Duration, rec *notif.Recurrence, err error) {
	rythme := f("repeter")
	if rythme == "" || rythme == "non" {
		debut, d, err = lireFenetre(f, t) // durée ou « jusqu'à » (SPEC § 215)
		return debut, d, nil, err
	}
	de, err1 := time.Parse("15:04", f("de"))
	a, err2 := time.Parse("15:04", f("a"))
	if err1 != nil || err2 != nil {
		return t, 0, nil, errors.New("heures « de » et « à » attendues (HH:MM)")
	}
	d = a.Sub(de)
	if d <= 0 {
		d += 24 * time.Hour
	}
	rec = &notif.Recurrence{Rythme: rythme, Jours: jours, Heure: f("de"), Duree: alertes.Duree(d), Fuseau: fuseau.Load().String()}
	if rythme == "mois" {
		rec.JourMois, _ = strconv.Atoi(f("jour_mois"))
	}
	return t, d, rec, rec.Valider()
}

// lireDebut : « AAAA-MM-JJTHH:MM » (champ datetime-local), heure de Paris ;
// vide = maintenant.
func lireDebut(s string, t time.Time) (time.Time, error) {
	if s == "" {
		return t, nil
	}
	d, err := time.ParseInLocation("2006-01-02T15:04", s, fuseau.Load())
	if err != nil {
		return t, errors.New("date de début illisible")
	}
	return d, nil
}

// silenceSansCode : durée d'un silence posé sans code 2FA (au-delà : code
// ou mode administration).
const silenceSansCode = 24 * time.Hour

func (c *Console) postSourdine(q *req) {
	ctx := q.r.Context()
	f := func(k string) string { return strings.TrimSpace(q.r.PostFormValue(k)) }
	id, _ := strconv.ParseInt(f("id"), 10, 64)
	var err error
	ok := "fait"
	action := f("action")
	// Modification (SPEC § 215) : en cas de refus, retour au formulaire de
	// modification (rempli avec ce qui est en base).
	quoi, modif := strings.CutSuffix(action, "_modifier")
	vers := "/mute"
	// Ce qui fait taire des alertes longtemps demande le code 2FA ou le mode
	// administration (audit du 16/11, SPEC § 34) : maintenance, inhibition,
	// dépendance (création ou modification), silence qui finit dans plus de
	// silenceSansCode (SPEC § 315 : un silence court posé pour plus tard aussi). Un silence court, annuler ou supprimer restent sans
	// code (gestes courants, sans risque).
	switch quoi {
	case "maintenance", "inhibition", "dependance", "dependances_conteneurs":
		if err := c.verifierCode(q); err != nil {
			if modif {
				vers = "/mute?modifier=" + quoi + ":" + strconv.FormatInt(id, 10)
			}
			c.retour(q, vers, err, "")
			return
		}
	}
	switch action {
	case "silence", "silence_modifier":
		var d time.Duration
		var debut time.Time
		var sel string
		if debut, d, err = lireFenetre(f, q.t); err == nil && debut.Add(d).Sub(q.t) > silenceSansCode {
			err = c.verifierCode(q)
		}
		if err == nil {
			sel, err = c.lireCibleFormulaire(ctx, q.r.PostForm, "selecteur", false)
		}
		if err == nil {
			if modif {
				err = notif.ModifierSilence(ctx, c.db, id, sel, debut, d, q.qui(), f("commentaire"), q.t)
			} else {
				_, err = notif.AjouterSilence(ctx, c.db, sel, debut, d, q.qui(), f("commentaire"), q.t)
			}
		}
		ok = "silence posé"
		if modif {
			ok = "silence modifié"
		}
	case "silence_annuler":
		err = notif.AnnulerSilence(ctx, c.db, id, q.qui(), q.t)
		ok = "silence annulé"
	case "maintenance", "maintenance_modifier":
		var cible string
		debut, d, rec, e := lireMaintenance(f, q.r.PostForm["jours"], q.t)
		if err = e; err == nil {
			cible, err = c.lireCibleFormulaire(ctx, q.r.PostForm, "cible", true)
		}
		if err == nil {
			if modif {
				err = notif.ModifierMaintenance(ctx, c.db, id, cible, debut, debut.Add(d), rec, q.qui(), f("commentaire"), q.t)
			} else {
				_, err = notif.AjouterMaintenance(ctx, c.db, cible, debut, debut.Add(d), rec, q.qui(), f("commentaire"), q.t)
			}
		}
		ok = "maintenance enregistrée"
	case "inhibition", "inhibition_modifier":
		// Listes (SPEC § 216) ou sélecteurs saisis (mode avancé).
		source, cible, egales, e := lireInhibition(q.r.PostForm)
		switch {
		case e != nil:
			err = e
		case modif:
			err = notif.ModifierInhibition(ctx, c.db, id, source, cible, egales, q.qui(), f("commentaire"), q.t)
		default:
			_, err = notif.AjouterInhibition(ctx, c.db, source, cible, egales, q.qui(), f("commentaire"), q.t)
		}
		ok = "règle de silence enregistrée"
	case "dependance", "dependance_modifier":
		enfant, parent, e := c.lireDependance(ctx, q.r.PostForm)
		switch {
		case e != nil:
			err = e
		case modif:
			err = notif.ModifierDependance(ctx, c.db, id, enfant, parent, q.qui(), f("commentaire"), q.t)
		default:
			_, err = notif.AjouterDependance(ctx, c.db, enfant, parent, q.qui(), f("commentaire"), q.t)
		}
		ok = "dépendance enregistrée"
	case "dependances_conteneurs": // SPEC § 220
		vers = "/mute#dependances-conteneurs"
		err = notif.EcrireDepConteneurs(ctx, c.db, q.r.PostFormValue("dep_conteneurs"), c.verifierCiblesConteneurs, q.qui(), q.t)
		ok = "dépendances des conteneurs enregistrées"
	case "supprimer":
		err = notif.SupprimerElement(ctx, c.db, f("table"), id, q.qui(), q.t)
		ok = "supprimé"
	default:
		err = errors.New("action inconnue")
	}
	if err != nil && modif && !errors.Is(err, notif.ErrIntrouvable) {
		vers = "/mute?modifier=" + quoi + ":" + strconv.FormatInt(id, 10)
	}
	c.retour(q, vers, err, ok)
}

// causeProbable (SPEC § 98) : pour une alerte de CPU, de charge ou de
// mémoire (d'après l'expression et le nom de la règle), les 3 processus les plus gourmands relevés par l'agent juste
// après le début (relevé de la minute qui contient le début).
func (c *Console) causeProbable(ctx context.Context, machine, expr string, debut time.Time) ([]processusCause, string, time.Time) {
	if machine == "" || debut.IsZero() {
		return nil, "", time.Time{}
	}
	e := strings.ToLower(expr)
	serie, quoi := "", ""
	switch {
	case regleProcesseur(e):
		serie, quoi = "mirador_processus_cpu_pourcent", "CPU"
	case regleMemoire(e):
		serie, quoi = "mirador_processus_memoire_octets", "mémoire"
	default:
		return nil, "", time.Time{}
	}
	t := debut.Add(90 * time.Second) // le relevé qui couvre la minute du début
	if t.After(c.maintenant()) {
		t = c.maintenant()
	}
	ech, err := c.instant(ctx, `topk(3, `+serie+`{instance="`+echapperPromQL(machine)+`"})`, t)
	if err != nil || len(ech) == 0 {
		return nil, "", time.Time{}
	}
	sort.Slice(ech, func(i, j int) bool { return ech[i].Valeur > ech[j].Valeur })
	var out []processusCause
	for _, x := range ech {
		v := strconv.FormatFloat(x.Valeur, 'f', 0, 64) + " %"
		if quoi == "mémoire" {
			v = tailleLisible(int64(x.Valeur))
		}
		out = append(out, processusCause{Nom: x.Etiquettes.Get("nom"), Groupe: x.Etiquettes.Get("groupe"), Valeur: v})
	}
	return out, quoi, t
}

// regleSSH : alertes fermées par « C'est moi » (adresse SSH connue).
func regleSSH(regle string) bool {
	return regle == "SshAdresseNouvelle" || regle == "SshReussiApresEchecs" || regle == "SuiteSuspecte" || regle == "SshHeureInhabituelle"
}
