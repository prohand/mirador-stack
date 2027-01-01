// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/durees"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/notif"
	"mirador-stack/internal/server/servicesmetier"
	essais "mirador-stack/internal/sondes"
)

// Fiches (SPEC § 56, idée reprise de New Relic « entity overview ») : même
// présentation pour une sonde, un service ou un conteneur (la machine a
// déjà la sienne, qui reçoit les mêmes blocs Liens et Étiquettes) : en-tête,
// raccourcis (logs, alertes, disponibilité), 4 tuiles, une courbe sur 24 h,
// alertes en cours, liens, étiquettes, derniers événements.

type tuileFiche struct{ Titre, Valeur, Classe string }

type raccourciFiche struct{ Titre, Lien string }

type donneesFiche struct {
	E           element
	Tuiles      []tuileFiche
	Raccourcis  []raccourciFiche
	TitreCourbe string
	// SansCourbe : moins de deux mesures sur 24 h.
	SansCourbe bool
	// CourbeJSON : données de la courbe, pour graphes.js.
	CourbeJSON string
	// SeuilLente : seuil « lente » de la sonde, écrit sous le titre.
	SeuilLente string
	Alertes    []resumeAlerte
	Evenements []evenement
	EvMachine  []evenement // conteneur : changements de sa machine, à part (SPEC § 567)
	Etiquettes string      // formulaire
	Retour     string
	// Sonde : formulaire « Modifier la sonde » (retour du 19/11).
	Sonde *essais.Sonde
	// PostQuantique : « post-quantique : oui », « non » ; vide : pas lu ou pas
	// un site HTTPS (SPEC § 575).
	PostQuantique string
	// RefusChrome : le certificat du site ne passera plus dans Chrome (§ 607).
	RefusChrome string
	// « Vérifier maintenant » (SPEC § 108) : possible, sinon pourquoi ;
	// EnEssai : page ouverte juste après une demande (mise à jour seule).
	Verifiable    bool
	PasVerifiable string
	EnEssai       bool
	// Chemin réseau (SPEC § 248.8) : dernière trace ; Tracable : bouton
	// « Tracer le chemin » (sondes du serveur).
	Trace    *traceVue
	Tracable bool
	Depuis   []string // serveur + collecteurs
	Toutes   []string // machines approuvées (« Machine liée »)
	// Application : état détaillé (SPEC § 122).
	App *ficheApp
	// Dernières alertes de l'élément, avec le retour à la normale (§ 72).
	Dernieres *blocDernieresAlertes
	// Conteneur : pastilles, pourquoi, cases, graphiques (SPEC § 123).
	Conteneur *ficheConteneur
}

func (c *Console) ficheElement(q *req, cle string) {
	ctx := q.r.Context()
	var e *element
	for _, x := range c.elementsDuParc(ctx, c.parcLeger(q), q.t) {
		if x.Cle == cle {
			x := x
			e = &x
			break
		}
	}
	if e == nil {
		if strings.HasPrefix(cle, "c:") && c.conteneurDisparu(q, q.r.PathValue("machine"), q.r.PathValue("nom")) {
			return
		}
		c.rendreCode(q, 404, "introuvable", "Élément introuvable", "machines", nil)
		return
	}
	d := donneesFiche{E: *e, Etiquettes: texteEtiquettesElement(e.Etiquettes), Retour: q.r.URL.Path}
	if strings.HasPrefix(cle, "s:") {
		// Machine et origine de l'essai : déjà en haut de la fiche (SPEC § 340).
		d.E.Liens = slices.DeleteFunc(slices.Clone(d.E.Liens), func(l lienElement) bool {
			return l.Quoi == "sonde la machine" || l.Quoi == "faite depuis"
		})
	}
	d.E.Liens = liensEnLangue(q.l, d.E.Liens)
	if nom, ok := strings.CutPrefix(cle, "s:"); ok {
		if ss, err := flotte.LireSondes(ctx, c.db); err == nil {
			for i := range ss {
				if ss[i].Nom == nom {
					d.Sonde = &ss[i]
					d.Verifiable, d.PasVerifiable = essaiPossible(ss[i], c.collecteursParNom(ctx))
					d.PasVerifiable = q.T(d.PasVerifiable)
					d.EnEssai = enEssai(q)
					d.Trace = c.traceSonde(ctx, ss[i], q.t)
					d.Tracable = ss[i].Depuis == essais.ServeurLocal && !ss[i].Pause && essais.HoteSonde(ss[i]) != ""
					if !q.admin() {
						// Sans identifiants ni requête (SPEC § 181, revue du 10/12).
						ss[i].Cible = essais.CibleSansSecret(ss[i].Cible)
					}
				}
			}
		}
		d.Depuis = []string{essais.ServeurLocal}
		d.Toutes = c.nomsMachines(ctx)
		if cs, err := flotte.Collecteurs(ctx, c.db); err == nil {
			d.Depuis = append(d.Depuis, cs...)
		}
	}
	r, _ := notif.LireReglages(ctx, c.db)
	pannes := c.pannes(ctx, r.ReglesPanne, q.t.Add(-30*24*time.Hour), q.t)
	dispo := func(iv []intervalle) string {
		total := 30 * 24 * 3600
		return q.V(pct(100*(1-float64(dureeDans(reunir(iv), q.t.Add(-30*24*time.Hour).Unix(), q.t.Unix()))/float64(total))) + " %")
	}
	instant := func(expr string) (float64, bool) {
		if c.lecteur == nil {
			return 0, false
		}
		ech, err := c.instant(ctx, expr, q.t)
		if err != nil || len(ech) == 0 || math.IsNaN(ech[0].Valeur) {
			return 0, false
		}
		return ech[0].Valeur, true
	}
	// Courbe sur 24 h, dessinée par graphes.js (axes, valeur au survol, zoom ;
	// SPEC § 301) : données dans la page, aucune demande de plus. seuil : 0,
	// pas de seuil.
	courbe := func(expr, nom, unite string, seuil float64) {
		if c.lecteur == nil {
			return
		}
		cb := c.courbe(ctx, []Requete{{ID: "A", Expr: expr}}, unite, nil, 24*time.Hour, q.t)
		if len(cb.Series) == 0 {
			return
		}
		cb.Series = cb.Series[:1]
		cb.Series[0].Nom = nom
		bons := 0
		for _, v := range cb.Series[0].V {
			if v != nil {
				bons++
			}
		}
		if bons < 2 { // un seul point : pas de trait, carte blanche
			d.SansCourbe = true
			return
		}
		cb.Erreur = ""
		if seuil > 0 {
			cb.Seuil = &seuil
		}
		if b, err := json.Marshal(cb); err == nil {
			d.CourbeJSON = string(b)
		}
	}
	// Alertes en cours qui le concernent.
	concerne := func(a alertes.Alerte) bool {
		switch {
		case strings.HasPrefix(cle, "s:"):
			return a.Etiquettes.Get("sonde") == e.Nom
		case strings.HasPrefix(cle, "v:"):
			return a.Etiquettes.Get("service") == e.Nom
		case strings.HasPrefix(cle, "c:"):
			return a.Machine() == e.Groupe && a.Etiquettes.Get("name") == e.Nom
		}
		return false
	}
	if c.opt.Alertes != nil {
		for _, a := range c.opt.Alertes.EnCours() {
			if a.Etat == alertes.Active && concerne(a) {
				d.Alertes = append(d.Alertes, resumeAlerte{ID: a.ID, Regle: a.Regle, Gravite: a.Gravite, Machine: a.Machine(), Resume: a.Resume,
					Etat: a.Etat, Depuis: a.Debut.UnixMilli()})
			}
		}
	}
	nbAlertes := strconv.Itoa(len(d.Alertes))
	switch {
	case strings.HasPrefix(cle, "s:"):
		sel := `{sonde="` + echapperPromQL(e.Nom) + `"}`
		med, ok := instant(`max(quantile_over_time(0.5, mirador_sonde_duree_secondes` + sel + `[24h]))`)
		mediane := "—"
		if ok {
			mediane = q.V(durees.Mesure(med))
		}
		d.Tuiles = []tuileFiche{{q.T("État"), q.T(e.Etat), e.Pastille()}, {q.T("Disponibilité 30 j"), dispo(pannes[cle]), ""},
			{q.T("Temps médian 24 h"), mediane, ""}, {q.T("Alertes en cours"), nbAlertes, ""}}
		d.TitreCourbe = q.T("Temps de réponse — 24 h")
		lente, mesures := essais.LenteDefaut, "mirador_sonde_duree_secondes"+sel
		if d.Sonde != nil {
			var intervalle time.Duration
			intervalle, lente = d.Sonde.Durees()
			// Essais espacés (jusqu'à 1 h) : la dernière mesure vaut jusqu'à la
			// suivante, sinon des points isolés, sans trait entre eux.
			if intervalle >= 4*time.Minute {
				mesures = fmt.Sprintf("last_over_time(%s[%ds])", mesures, int((intervalle + 2*time.Minute).Seconds()))
			}
			if d.Sonde.Type == essais.HTTP && strings.HasPrefix(d.Sonde.Cible, "https://") {
				derniere := func(serie string) (float64, bool) {
					return instant(`max(last_over_time(` + serie + `{sonde="` + echapperPromQL(e.Nom) + `",instance="` +
						echapperPromQL(instanceDe(*d.Sonde)) + `",cible="` + echapperPromQL(d.Sonde.Cible) + `"}[` + fenetreSondes + `]))`)
				}
				if v, ok := derniere("mirador_sonde_post_quantique"); ok {
					d.PostQuantique = textePostQuantique(q.l, v == 1)
				}
				if v, _ := derniere("mirador_sonde_autorite_p256"); v == 1 {
					if fin, _ := derniere("mirador_sonde_certificat_fin_timestamp_seconds"); refuseParChrome(fin) {
						d.RefusChrome = q.T(texteRefusChrome)
					}
				}
			}
		}
		d.SeuilLente = q.V(durees.Mesure(lente.Seconds()))
		courbe("max("+mesures+")", q.T("Temps de réponse"), "s", lente.Seconds())
		n := url.QueryEscape(e.Nom)
		d.Raccourcis = []raccourciFiche{{q.T("Page Sondes"), "/probes?sonde=" + n}, {q.T("Disponibilité"), "/uptime?element=" + url.QueryEscape(cle)},
			{q.T("Alertes"), "/alerts?sonde=" + n}, {q.T("Incidents"), "/incidents?sonde=" + n}, {q.T("Événements"), "/events?element=" + n}}
		if d.Sonde != nil && d.Sonde.Machine != "" {
			d.Raccourcis = append(d.Raccourcis, raccourciFiche{q.T("Machine") + " " + d.Sonde.Machine, "/machines/" + url.PathEscape(d.Sonde.Machine) + "#sondes"})
		}
	case strings.HasPrefix(cle, "v:"):
		// Périodes où l'application elle-même était en panne, comme sur la
		// page de statut : un élément secondaire ou redondant arrêté, ou une
		// application dégradée, ne compte pas ; un conteneur ou un service
		// en panne compte.
		var iv []intervalle
		for _, x := range c.historiqueApplications(ctx, q.t.Add(-30*24*time.Hour), q.t)[e.Nom] {
			if x.panne {
				iv = append(iv, intervalle{x.d, x.f})
			}
		}
		d.Tuiles = []tuileFiche{{q.T("État"), q.T(e.Etat), e.Pastille()}, {q.T("Disponibilité 30 j"), dispo(iv), ""},
			{q.T("Éléments"), strconv.Itoa(len(e.Liens)), ""}, {q.T("Alertes en cours"), nbAlertes, ""}}
		d.TitreCourbe = q.T("État de l'application — 24 h (0 : OK, 1 : dégradée, 2 : en panne)")
		courbe(`max(mirador_service_etat{service="`+echapperPromQL(e.Nom)+`"})`, q.T("État"), "", 0)
		n := url.QueryEscape(e.Nom)
		d.Raccourcis = []raccourciFiche{{q.T("Page Applications"), "/applications?nom=" + n}, {q.T("Incidents"), "/incidents?application=" + n},
			{q.T("Alertes"), "/alerts?application=" + n}, {q.T("Événements"), "/events?element=" + n}}
	case strings.HasPrefix(cle, "c:"):
		sel := `{instance="` + echapperPromQL(e.Groupe) + `", name="` + echapperPromQL(e.Nom) + `"}`
		cpu, mem, redem := "—", "—", "0"
		if v, ok := instant(`max(100 * rate(node_docker_container_cpu_seconds_total` + sel + `[5m]))`); ok {
			cpu = q.Tf("%s d'un cœur", q.V(virgule(formatPct(v))))
		}
		if v, ok := instant(`max(node_docker_container_memory_bytes` + sel + `)`); ok {
			mem = q.V(virgule(tailleLisible(int64(v))))
		}
		if v, ok := instant(`max(round(increase(node_docker_container_restart_count` + sel + `[24h])))`); ok {
			redem = strconv.FormatFloat(v, 'f', 0, 64)
		}
		d.Conteneur = c.lireFicheConteneur(ctx, q.l, e.Groupe, e.Nom, q.r.URL.Query().Get("periode"), q.t)
		if d.Conteneur == nil {
			d.Tuiles = []tuileFiche{{q.T("État"), q.T(e.Etat), e.Pastille()}, {q.T("Processeur"), cpu, ""}, {q.T("Mémoire"), mem, ""}, {q.T("Redémarrages 24 h"), redem, ""}}
			d.TitreCourbe = q.T("Processeur — 24 h (% d'un cœur)")
			courbe(`max(100 * rate(node_docker_container_cpu_seconds_total`+sel+`[5m]))`, q.T("Processeur"), "percent", 0)
		}
		qs := url.Values{"host": {e.Groupe}, "container": {e.Nom}}
		d.Raccourcis = []raccourciFiche{{q.T("Logs du conteneur"), "/logs?" + qs.Encode()}, {q.T("Machine") + " " + e.Groupe, "/machines/" + url.PathEscape(e.Groupe)},
			{q.T("Page Conteneurs"), "/containers?machine=" + url.QueryEscape(e.Groupe)},
			{q.T("Alertes"), "/alerts?" + url.Values{"machine": {e.Groupe}, "conteneur": {e.Nom}}.Encode()},
			{q.T("Événements"), "/events?" + url.Values{"machine": {e.Groupe}, "element": {e.Nom}}.Encode()}}
	}
	// Application (SPEC § 122) : pourquoi, frise des 30 jours, éléments.
	if nom, ok := strings.CutPrefix(cle, "v:"); ok {
		if ss, err := servicesmetier.Lire(ctx, c.db); err == nil {
			for _, s := range ss {
				if s.Nom != nom {
					continue
				}
				var enCours []alertes.Alerte
				if c.opt.Alertes != nil {
					enCours = c.opt.Alertes.EnCours()
				}
				etats := servicesmetier.Calculer(ctx, c.lecteurServices(), enCours, r.ReglesPanne, c.sondesReglees(ctx), c.machinesEnregistrees(ctx), []servicesmetier.Service{s}, q.t)
				if len(etats) == 1 {
					d.App = &ficheApp{EtatService: etats[0], infoApp: c.infosAppsL(ctx, q.l, etats, q.t)[s.Nom]}
					if q.admin() {
						d.Raccourcis = append(d.Raccourcis, raccourciFiche{q.T("Modifier"), "/applications?modifier=" + url.QueryEscape(s.Nom) + "#editeur"})
					}
				}
			}
		}
	}
	// Dernières alertes de l'élément (§ 72).
	switch {
	case strings.HasPrefix(cle, "s:"):
		d.Dernieres = c.dernieresAlertes(ctx, alertes.Filtre{Sonde: e.Nom}, "/alerts?sonde="+url.QueryEscape(e.Nom), q.t).enLangue(q.l)
	case strings.HasPrefix(cle, "v:"):
		d.Dernieres = c.dernieresAlertes(ctx, alertes.Filtre{Application: e.Nom}, "/alerts?application="+url.QueryEscape(e.Nom), q.t).enLangue(q.l)
	case strings.HasPrefix(cle, "c:"):
		d.Dernieres = c.dernieresAlertes(ctx, alertes.Filtre{Machine: e.Groupe, Conteneur: e.Nom},
			"/alerts?"+url.Values{"machine": {e.Groupe}, "conteneur": {e.Nom}}.Encode(), q.t).enLangue(q.l)
	}
	// Derniers événements (7 jours) qui le citent.
	// Filtre « Cite » appliqué dans les requêtes (relecture du 21/11 : on
	// cherchait avant dans les 300 derniers événements du parc seulement).
	periode := filtreEvenements{Debut: q.t.Add(-7 * 24 * time.Hour), Fin: q.t, SansAuto: true, Max: 15, Admin: q.admin()}
	cite := periode
	cite.Cite = e.Nom
	d.Evenements = c.journalEvenements(ctx, cite)
	if strings.HasPrefix(cle, "c:") && e.Groupe != "" {
		// Conteneur : aussi les changements de sa machine.
		chgt := periode
		chgt.Machine, chgt.Types = e.Groupe, map[string]bool{evChangement: true}
		deja := map[evenement]bool{}
		for _, x := range d.Evenements {
			deja[x] = true
		}
		d.EvMachine = slices.DeleteFunc(c.journalEvenements(ctx, chgt), func(x evenement) bool { return deja[x] })
		d.EvMachine = traduireEvenements(q.l, d.EvMachine[:min(len(d.EvMachine), 10)])
	}
	d.Evenements = traduireEvenements(q.l, d.Evenements)
	// Lien du menu en surbrillance : la liste de cette sorte d'élément.
	menu := "machines"
	switch {
	case strings.HasPrefix(cle, "s:"):
		menu = "sondes"
	case strings.HasPrefix(cle, "v:"):
		menu = "services"
	case strings.HasPrefix(cle, "c:"):
		menu = "conteneurs"
	}
	c.rendre(q, "fiche", e.Nom, menu, d)
}

func (c *Console) ficheSonde(q *req)   { c.ficheElement(q, "s:"+q.r.PathValue("nom")) }
func (c *Console) ficheService(q *req) { c.ficheElement(q, "v:"+q.r.PathValue("nom")) }
func (c *Console) ficheConteneur(q *req) {
	c.ficheElement(q, "c:"+q.r.PathValue("machine")+"/"+q.r.PathValue("nom"))
}

// ficheApp : état d'une application sur sa fiche.
type ficheApp struct {
	servicesmetier.EtatService
	infoApp
}
