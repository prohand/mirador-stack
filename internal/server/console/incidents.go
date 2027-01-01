// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/servicesmetier"
	"mirador-stack/internal/server/stockage/journaux"
)

// Incidents (SPEC § 54, idée reprise de New Relic « issues ») : alertes qui
// forment un même problème, avec une frise (journal d'événements, § 53),
// les logs d'erreur et des notes.
//
// Calculés à partir de l'historique des alertes, sans rien garder de plus :
// une alerte rejoint un incident si elle commence au plus 10 min après la
// fin (ou pendant) d'une alerte de l'incident, et touche la même machine,
// le même site ou un même service. Numéro de l'incident : celui de sa
// première alerte (les notes y sont attachées). Il ne change plus une fois
// l'incident suivi, voir numeroter.

const (
	ecartIncident    = 10 * time.Minute
	periodeIncidents = 30 * 24 * time.Hour
	maxAlertesLues   = 3000
	tailleMaxNote    = 1000
)

type alerteIncident struct {
	ID                   int64
	Regle, Gravite       string
	Machine, Site, Sonde string
	Service              string    // service touché (ServiceEnPanne…)
	Debut, Fin           time.Time // Fin zéro : en cours
	Resume               string
}

type incident struct {
	ID         int64
	Numeros    []int64 // ID, et ses anciens numéros qui portent des notes ou un suivi
	Titre      string
	Alertes    []alerteIncident
	Debut, Fin time.Time // Fin zéro : en cours
	Gravite    string
	Machines   []string
	Services   []string
	Suivi      string // encours, clos ; vide : pas suivi (SPEC § 360)
	Prise      string // « pris en charge par admin à 03:24 »
	DureeTexte string
	// Pour écrire le titre et la prise en charge dans une autre langue
	// (SPEC § 159) : le titre est recalculé, la prise en charge reprise de
	// ses valeurs.
	titreL func(l i18n.Langue) string
	// priseJour : « 18/12 », vide si c'est le jour du début.
	prisePar, priseA, priseJour string
}

// traduire : titre, prise en charge et durée dans une langue (le calcul
// est fait en français, une fois).
func (i *incident) traduire(l i18n.Langue) {
	if l != i18n.EN || i == nil {
		return
	}
	if i.titreL != nil {
		i.Titre = i.titreL(l)
	}
	if i.Prise != "" {
		i.Prise = i.textePrise(l)
	}
	i.DureeTexte = i18n.Valeur(l, i.DureeTexte)
}

// textePrise : qui s'en occupe et depuis quand. Le jour n'est dit que s'il
// n'est pas celui du début (SPEC § 529).
func (i *incident) textePrise(l i18n.Langue) string {
	if i.priseJour != "" {
		return i18n.Tf(l, "pris en charge par %s le %s à %s", i.prisePar, i.priseJour, i.priseA)
	}
	return i18n.Tf(l, "pris en charge par %s à %s", i.prisePar, i.priseA)
}

func (i *incident) EnCours() bool { return i.Fin.IsZero() }

// Etats du suivi (SPEC § 360).
const (
	suiviEnCours = "encours"
	suiviClos    = "clos"
)

// Etat : où en est l'incident : ouvert (alertes en cours, personne ne le
// suit), encours, clos, ou resolu (alertes finies, jamais suivi).
func (i *incident) Etat() string {
	switch {
	case i.Suivi != "":
		return i.Suivi
	case i.EnCours():
		return "ouvert"
	}
	return "resolu"
}

// etatsIncident : libellé et couleur de la pastille.
var etatsIncident = map[string][2]string{"ouvert": {"Ouvert", "erreur"}, suiviEnCours: {"En cours de traitement", "attention"},
	suiviClos: {"Clos", ""}, "resolu": {"Résolu", "ok"}}

func (i *incident) EtatTitre() string  { return etatsIncident[i.Etat()][0] }
func (i *incident) EtatClasse() string { return etatsIncident[i.Etat()][1] }

// Est : le numéro n est-il celui de cet incident, d'avant ou de maintenant ?
func (i *incident) Est(n int64) bool {
	return i.ID == n || slices.Contains(i.Numeros, n) || slices.ContainsFunc(i.Alertes, func(a alerteIncident) bool { return a.ID == n })
}

// cleAncres : réglage qui garde, pour un incident suivi qui dure, une alerte
// récente (numéro d'incident → alerte). Sa première alerte finit par sortir de
// la période lue : sans ancre, le numéro changeait et l'incident perdait ses
// notes et son suivi (bug 99).
const cleAncres = "incidents.ancres"

const (
	ancrerApres = 7 * 24 * time.Hour // pas d'ancre pour un incident plus court
	maxAncres   = 200
	ancrerTous  = 24 * time.Hour // au plus une écriture par jour et par incident
)

// numeroter : numéro de chaque incident. Celui de ses notes ou de son suivi
// s'il en a (le plus petit), sinon celui de sa première alerte.
func (c *Console) numeroter(ctx context.Context, l []*incident) {
	suivis := map[int64]bool{}
	err := c.parcourirLignes(ctx, `SELECT incident FROM suivi_incidents UNION SELECT incident FROM notes_incidents`, nil, func(lire func(...any) error) error {
		var n int64
		err := lire(&n)
		suivis[n] = true
		return err
	})
	if err != nil {
		c.journal.Warn("numéros des incidents", "erreur", err)
	}
	if len(suivis) == 0 {
		return
	}
	par := map[int64]*incident{} // alerte → incident
	for _, i := range l {
		for _, a := range i.Alertes {
			par[a.ID] = i
			if suivis[a.ID] {
				i.Numeros = append(i.Numeros, a.ID)
			}
		}
	}
	ancres, err := c.lireAncres(ctx)
	if err != nil {
		c.journal.Warn("numéros des incidents", "erreur", err)
	}
	for n, alerte := range ancres {
		if i := par[alerte]; i != nil && suivis[n] && par[n] == nil {
			i.Numeros = append(i.Numeros, n)
		}
	}
	for _, i := range l {
		if len(i.Numeros) > 0 {
			slices.Sort(i.Numeros)
			i.ID = i.Numeros[0]
		}
	}
}

func (c *Console) lireAncres(ctx context.Context) (map[int64]int64, error) {
	out := map[int64]int64{}
	_, err := lireJSONReglage(ctx, c.db, cleAncres, &out)
	return out, err
}

// ancrer : garde une alerte récente de chaque incident suivi qui dure. Rien
// n'est écrit dans le cas courant. Un incident absent de la liste (lecture
// coupée) garde son ancre ; au-delà de maxAncres, les plus vieilles partent.
func (c *Console) ancrer(ctx context.Context, l []*incident, t time.Time) {
	if perimetreDe(ctx) != nil {
		return // compte limité : il ne voit pas tout
	}
	ancres, err := c.lireAncres(ctx)
	if err != nil || ctx.Err() != nil {
		return
	}
	garder, change := maps.Clone(ancres), false
	for _, i := range l {
		if len(i.Numeros) == 0 || t.Sub(i.Debut) < ancrerApres {
			continue
		}
		derniere := i.Alertes[len(i.Alertes)-1]
		var avant time.Time // début de l'alerte gardée jusqu'ici
		for _, n := range i.Numeros {
			for _, a := range i.Alertes {
				if a.ID == ancres[n] {
					avant = a.Debut
				}
			}
		}
		nouvelle := derniere.Debut.Sub(avant) >= ancrerTous
		for _, n := range i.Numeros {
			if nouvelle || garder[n] == 0 {
				garder[n], change = derniere.ID, true
			}
		}
	}
	if !change {
		return
	}
	for len(garder) > maxAncres {
		vieille := int64(0)
		for n, a := range garder {
			if vieille == 0 || a < garder[vieille] {
				vieille = n
			}
		}
		delete(garder, vieille)
	}
	brut, err := json.Marshal(garder)
	if err == nil {
		_, err = c.db.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, 'mirador')
			ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le, modifie_par = excluded.modifie_par`,
			cleAncres, string(brut), t.Unix())
	}
	if err != nil {
		c.journal.Warn("numéros des incidents", "erreur", err)
	}
}

// lireSuivis pose l'état de suivi. Une alerte commencée après la clôture
// rouvre l'incident.
func (c *Console) lireSuivis(ctx context.Context, l []*incident) {
	par := map[int64]*incident{}
	for _, i := range l {
		for _, n := range i.Numeros {
			par[n] = i
		}
	}
	// Du plus ancien au plus récent : le dernier état écrit compte.
	err := c.parcourirLignes(ctx, `SELECT incident, etat, le FROM suivi_incidents ORDER BY le`, nil, func(lire func(...any) error) error {
		var id, le int64
		var etat string
		if err := lire(&id, &etat, &le); err != nil {
			return err
		}
		i := par[id]
		if i == nil {
			return nil
		}
		if etat == suiviClos && slices.ContainsFunc(i.Alertes, func(a alerteIncident) bool { return a.Debut.After(time.Unix(le, 0).Add(time.Second)) }) {
			i.Suivi = ""
			return nil
		}
		i.Suivi = etat
		return nil
	})
	if err != nil {
		c.journal.Warn("suivi des incidents", "erreur", err)
	}
}
func (i *incident) Duree(t time.Time) string {
	f := i.Fin
	if f.IsZero() {
		f = t
	}
	return dureeLisible(f.Sub(i.Debut))
}

// cles : ce qui relie une alerte aux autres (machine, site, services).
func (a alerteIncident) cles(services map[string][]string) []string {
	var out []string
	if a.Machine != "" {
		out = append(out, "m:"+a.Machine)
		for _, s := range services["m:"+a.Machine] {
			out = append(out, "v:"+s)
		}
	}
	if a.Site != "" {
		out = append(out, "s:"+a.Site)
	}
	if a.Sonde != "" {
		for _, s := range services["o:"+a.Sonde] {
			out = append(out, "v:"+s)
		}
	}
	if a.Service != "" {
		out = append(out, "v:"+a.Service)
	}
	return out
}

// incidentsDe : alertes de la période regroupées, les plus récents d'abord.
// Les alertes d'avant la période sont lues aussi : un incident à cheval sur
// son début garde sa première alerte, donc son numéro.
func (c *Console) incidentsDe(ctx context.Context, debut, fin time.Time) []*incident {
	sites := map[string]string{}
	if ms, err := c.machines(ctx); err == nil {
		for _, m := range ms {
			sites[m.Nom] = m.Site
		}
	}
	// Liens des services (SPEC § 50) : machine, conteneur (sa machine), sonde → services.
	services := map[string][]string{}
	if svcs, err := servicesmetier.Lire(ctx, c.db); err == nil {
		for _, s := range svcs {
			for _, x := range s.Composants {
				switch x.Sorte {
				case servicesmetier.Machine:
					services["m:"+x.Nom] = append(services["m:"+x.Nom], s.Nom)
				case servicesmetier.Conteneur:
					m, _, _ := strings.Cut(x.Nom, "/")
					services["m:"+m] = append(services["m:"+m], s.Nom)
				case servicesmetier.Sonde:
					services["o:"+x.Nom] = append(services["o:"+x.Nom], s.Nom)
				}
			}
		}
	}
	// Sonde rangée sous une machine (SPEC § 60) : son alerte va avec la machine.
	machineSonde := map[string]string{}
	if ss, err := flotte.LireSondes(ctx, c.db); err == nil {
		for _, s := range ss {
			if s.Machine != "" {
				machineSonde[s.Nom] = s.Machine
			}
		}
	}
	// Les plus RÉCENTES au-delà de la borne, remises ensuite dans l'ordre
	// (relecture du 21/11 : la borne gardait les plus anciennes, et une panne
	// en cours disparaissait quand une règle oscillait beaucoup).
	rows, err := c.db.QueryContext(ctx, `SELECT * FROM (SELECT id, regle, etiquettes, gravite, active_le, fin, resume, acquittee_par, acquittee_le FROM alertes
		WHERE active_le > 0 AND active_le <= ? AND (fin = 0 OR fin >= ?) AND gravite IN ('critical', 'warning')
		ORDER BY active_le DESC LIMIT ?) ORDER BY active_le`, fin.UnixMilli(), debut.Add(-periodeIncidents).UnixMilli(), maxAlertesLues)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var tous []*incident
	ouverts := map[string]*incident{} // clé → incident encore « joignable »
	finIncident := map[*incident]time.Time{}
	for rows.Next() {
		var a alerteIncident
		var etq, par string
		var d, f, ackLe int64
		if rows.Scan(&a.ID, &a.Regle, &etq, &a.Gravite, &d, &f, &a.Resume, &par, &ackLe) != nil {
			continue
		}
		var e map[string]string
		_ = json.Unmarshal([]byte(etq), &e)
		a.Machine, a.Sonde, a.Service = e["instance"], e["sonde"], e["service"]
		if a.Machine == "mirador-server" && a.Sonde != "" {
			a.Machine = ""
		}
		if m := machineSonde[a.Sonde]; a.Sonde != "" && m != "" {
			a.Machine = m
		}
		a.Site = sites[a.Machine]
		a.Debut = time.UnixMilli(d)
		if f > 0 {
			a.Fin = time.UnixMilli(f)
		}
		finA := a.Fin
		if finA.IsZero() {
			finA = fin
		}
		// Incident joignable : une de ses clés, fini il y a moins de 10 min.
		var cible *incident
		for _, k := range a.cles(services) {
			if inc := ouverts[k]; inc != nil && !a.Debut.After(finIncident[inc].Add(ecartIncident)) {
				cible = inc
				break
			}
		}
		if cible == nil {
			cible = &incident{ID: a.ID, Debut: a.Debut}
			tous = append(tous, cible)
		}
		cible.Alertes = append(cible.Alertes, a)
		if finA.After(finIncident[cible]) {
			finIncident[cible] = finA
		}
		for _, k := range a.cles(services) {
			ouverts[k] = cible
		}
		if par != "" && cible.Prise == "" {
			le := time.UnixMilli(ackLe).In(fuseau.Load())
			cible.prisePar, cible.priseA = strings.TrimPrefix(par, "web:"), le.Format("15:04")
			if !memeJour(le, cible.Debut) {
				cible.priseJour = le.Format("02/01")
			}
			cible.Prise = cible.textePrise(i18n.FR)
		}
	}
	c.lectureIncomplete(rows.Err(), "incidentsDe")
	c.numeroter(ctx, tous)
	tous = slices.DeleteFunc(tous, func(i *incident) bool { return finIncident[i].Before(debut) })
	for _, inc := range tous {
		c.completerIncident(inc, services)
		inc.DureeTexte = inc.Duree(fin)
	}
	c.lireSuivis(ctx, tous)
	sort.SliceStable(tous, func(i, j int) bool {
		if tous[i].EnCours() != tous[j].EnCours() {
			return tous[i].EnCours()
		}
		return tous[i].Debut.After(tous[j].Debut)
	})
	return tous
}

// completerIncident : fin, gravité, machines, services, titre.
func (c *Console) completerIncident(inc *incident, services map[string][]string) {
	enCours := false
	vusM, vusS := map[string]bool{}, map[string]bool{}
	sites := map[string]bool{}
	muettes := 0
	var service string
	for _, a := range inc.Alertes {
		if a.Fin.IsZero() {
			enCours = true
		} else if a.Fin.After(inc.Fin) {
			inc.Fin = a.Fin
		}
		if a.Gravite == "critical" {
			inc.Gravite = "critical"
		} else if inc.Gravite == "" {
			inc.Gravite = a.Gravite
		}
		if a.Machine != "" && !vusM[a.Machine] {
			vusM[a.Machine] = true
			inc.Machines = append(inc.Machines, a.Machine)
		}
		for _, k := range a.cles(services) {
			if s, ok := strings.CutPrefix(k, "v:"); ok && !vusS[s] {
				vusS[s] = true
				inc.Services = append(inc.Services, s)
			}
			if s, ok := strings.CutPrefix(k, "s:"); ok {
				sites[s] = true
			}
		}
		if a.Regle == "AgentMuet" {
			muettes++
		}
		if (strings.HasPrefix(a.Regle, "ApplicationEnPanne") || strings.HasPrefix(a.Regle, "ServiceEnPanne")) && a.Service != "" {
			service = a.Service
		}
	}
	if enCours {
		inc.Fin = time.Time{}
	}
	premiere := inc.Alertes[0]
	site := ""
	for s := range sites {
		site = s
	}
	services1 := ""
	if len(inc.Services) > 0 {
		services1 = inc.Services[0]
	}
	n := len(inc.Alertes)
	// Titre dans une langue : en français ici, en anglais à l'affichage
	// (traduire). Les noms (service, site, machine, sonde) restent tels quels.
	inc.titreL = func(l i18n.Langue) string {
		libelle := i18n.Message(l, libelleRegle(premiere.Regle))
		sep := " : "
		if l == i18n.EN {
			sep = ": "
		}
		var titre string
		switch {
		case service != "":
			titre = i18n.Tf(l, "%s en panne", service)
		case muettes >= 2 && len(sites) == 1:
			titre = i18n.Tf(l, "Site %s injoignable (%d machines)", site, muettes)
		case len(inc.Services) == 1 && n > 1:
			titre = services1 + sep + libelle
		case premiere.Machine != "":
			titre = premiere.Machine + sep + libelle
		case premiere.Sonde != "":
			// Clé avec le libellé : « Sonde %s » seul attraperait aussi
			// « Sonde X en échec (…) » dans les modèles du catalogue.
			titre = i18n.Tf(l, "Sonde %s : %s", premiere.Sonde, libelle)
		default:
			titre = libelle
		}
		if n > 1 {
			titre += i18n.Tf(l, " · %d alertes", n)
		}
		return titre
	}
	inc.Titre = inc.titreL(i18n.FR)
}

// --- Pages ------------------------------------------------------------------------

type donneesIncidents struct {
	Incidents []*incident
	EnCours   int
	FiltreSur filtreSur
	Suivis    []lienSuivi
}

// lienSuivi : filtre par état (ceux qui ont au moins un incident).
type lienSuivi struct {
	Titre, Lien string
	N           int
	Actif       bool
}

func (c *Console) pageIncidents(q *req) {
	d := donneesIncidents{Incidents: c.incidentsDe(q.r.Context(), q.t.Add(-periodeIncidents), q.t)}
	c.ancrer(q.r.Context(), d.Incidents, q.t)
	// Depuis une fiche (§ 68) : incidents d'une application, d'une sonde ou
	// d'une machine.
	v := q.r.URL.Query()
	if app, sonde, machine := v.Get("application"), v.Get("sonde"), v.Get("machine"); app != "" || sonde != "" || machine != "" {
		garde := d.Incidents[:0]
		for _, i := range d.Incidents {
			ok := (app != "" && slices.Contains(i.Services, app)) || (machine != "" && slices.Contains(i.Machines, machine))
			for _, a := range i.Alertes {
				ok = ok || (sonde != "" && a.Sonde == sonde)
			}
			if ok {
				garde = append(garde, i)
			}
		}
		d.Incidents = garde
		switch {
		case app != "":
			d.FiltreSur = filtreSur{q.Tf("l'application « %s »", app), "/incidents"}
		case sonde != "":
			d.FiltreSur = filtreSur{q.Tf("la sonde « %s »", sonde), "/incidents"}
		default:
			d.FiltreSur = filtreSur{q.Tf("la machine « %s »", machine), "/incidents"}
		}
	}
	nb, choisi := map[string]int{}, v.Get("etat")
	for _, i := range d.Incidents {
		nb[i.Etat()]++
	}
	lien := func(etat string) string {
		w := url.Values{}
		for _, k := range []string{"application", "sonde", "machine"} {
			if x := v.Get(k); x != "" {
				w.Set(k, x)
			}
		}
		if etat != "" {
			w.Set("etat", etat)
		}
		if len(w) == 0 {
			return "/incidents"
		}
		return "/incidents?" + w.Encode()
	}
	if len(nb) > 1 || nb[choisi] > 0 {
		d.Suivis = []lienSuivi{{Titre: "Tous", Lien: lien(""), N: len(d.Incidents), Actif: nb[choisi] == 0}}
		for _, e := range []string{"ouvert", suiviEnCours, suiviClos, "resolu"} {
			if nb[e] > 0 {
				d.Suivis = append(d.Suivis, lienSuivi{Titre: etatsIncident[e][0], Lien: lien(e), N: nb[e], Actif: choisi == e})
			}
		}
	}
	if nb[choisi] > 0 {
		d.Incidents = slices.DeleteFunc(d.Incidents, func(i *incident) bool { return i.Etat() != choisi })
	}
	for _, i := range d.Incidents {
		if i.EnCours() {
			d.EnCours++
		}
		i.traduire(q.l)
	}
	c.rendre(q, "incidents", "Incidents", "alertes", d)
}

type pointFrise struct {
	X                 float64 // 0 à 100 (%)
	Haut              bool
	Heure, Titre, Txt string
	Classe, Lien      string
}

type noteIncident struct {
	Le       time.Time
	Qui, Txt string
}

type donneesIncident struct {
	I                    *incident
	Points               []pointFrise
	BandeX, BandeL       float64
	Journal              []evenement
	Logs                 []ligneLogIncident
	Notes                []noteIncident
	DebutFrise, FinFrise string
	// AFermer : alertes d'un événement passé que « Clore » fermera, Vu :
	// dernier changement affiché (SPEC § 606).
	AFermer int
	Vu      int64
	// Jours : la fenêtre passe minuit, chaque heure est écrite avec son jour.
	Jours bool
	// Milieu : événements trop nombreux pour la frise (seulement dans la liste).
	Milieu int
	// Liste : plus d'un jour ; les points s'entasseraient d'un côté de la
	// frise, qui devient une liste comme au téléphone (SPEC § 568).
	Liste bool
}

// ApresDebut : place du « … » entre le début et la fin, dans la liste.
func (d donneesIncident) ApresDebut(k int) bool { return d.Liste && d.Milieu > 0 && k == friseDebut }

// Frise d'un incident (SPEC § 529) : ses premiers événements (ce qui a tout
// déclenché) et ses derniers. Avant, seuls les derniers : le début d'une longue
// panne n'y était plus.
const (
	friseDebut = 5
	friseFin   = 9
)

// memeJour : même date dans le fuseau de l'interface.
func memeJour(a, b time.Time) bool {
	loc := fuseau.Load()
	a, b = a.In(loc), b.In(loc)
	return a.Year() == b.Year() && a.YearDay() == b.YearDay()
}

type ligneLogIncident struct {
	Heure, Hote, Msg string
	t                int64 // ms : ordre des lignes
}

// incidentPar : incident qui contient l'alerte id (30 derniers jours).
func (c *Console) incidentPar(ctx context.Context, id int64, t time.Time) *incident {
	l := c.incidentsDe(ctx, t.Add(-periodeIncidents), t)
	c.ancrer(ctx, l, t)
	for _, i := range l {
		if i.Est(id) {
			return i
		}
	}
	return nil
}

func (c *Console) pageIncident(q *req) {
	ctx := q.r.Context()
	id, _ := strconv.ParseInt(q.r.PathValue("id"), 10, 64)
	inc := c.incidentPar(ctx, id, q.t)
	if inc == nil {
		c.rendreCode(q, 404, "introuvable", "Incident introuvable", "alertes", nil)
		return
	}
	inc.traduire(q.l)
	d := donneesIncident{I: inc}
	if c.opt.Alertes != nil && inc.EnCours() {
		var as []alertes.Alerte
		for _, a := range c.opt.Alertes.EnCours() {
			if inc.contient(a.ID) {
				as = append(as, a)
			}
		}
		for _, e := range c.evenementsPasses(ctx, q.l, as, q.t) {
			d.AFermer, d.Vu = d.AFermer+1, e.Vu
		}
	}
	fin := inc.Fin
	if fin.IsZero() {
		fin = q.t
	}
	// Fenêtre de la frise : 30 min avant (les changements qui ont précédé),
	// 5 min après.
	f0, f1 := inc.Debut.Add(-30*time.Minute), fin.Add(5*time.Minute)
	loc := fuseau.Load()
	d.Jours = !memeJour(f0, f1)
	d.Liste = f1.Sub(f0) > 24*time.Hour
	format := "15:04"
	if d.Jours {
		format = "02/01 15:04"
	}
	d.DebutFrise, d.FinFrise = f0.In(loc).Format(format), f1.In(loc).Format(format)
	pos := func(t time.Time) float64 { return 100 * float64(t.Sub(f0)) / float64(f1.Sub(f0)) }
	d.BandeX, d.BandeL = pos(inc.Debut), pos(fin)-pos(inc.Debut)
	machines := map[string]bool{}
	for _, m := range inc.Machines {
		machines[m] = true
	}
	ids := map[string]bool{}
	for _, a := range inc.Alertes {
		ids["/alerts/"+strconv.FormatInt(a.ID, 10)] = true
	}
	notes := c.notesIncident(ctx, inc)
	objets := map[string]bool{}
	for _, n := range append([]int64{inc.ID}, inc.Numeros...) {
		objets["incident "+strconv.FormatInt(n, 10)] = true
	}
	f := filtreEvenements{Debut: f0, Fin: f1, SansAuto: true, Max: 300, Admin: q.admin(), Garde: func(e evenement) bool {
		return ids[e.Lien] || (e.Machine != "" && machines[e.Machine] && e.Type != evReglage) || objets[e.Objet]
	}}
	d.Journal = c.journalEvenements(ctx, f)
	// Longue panne : cette lecture garde les plus récents de tout le parc, une
	// machine bavarde y cachait les autres. Le début est donc relu à part, et
	// chaque machine de l'incident aussi (5 au plus).
	if debut := inc.Debut.Add(time.Hour); debut.Before(f1) {
		lire := func(f filtreEvenements) { d.Journal = append(d.Journal, c.journalEvenements(ctx, f)...) }
		for _, m := range inc.Machines[:min(5, len(inc.Machines))] {
			f.Machine = m
			lire(f)
		}
		f.Machine, f.Fin = "", debut
		lire(f)
		sort.SliceStable(d.Journal, func(i, j int) bool { return d.Journal[i].Le.After(d.Journal[j].Le) })
		vus := map[evenement]bool{}
		d.Journal = slices.DeleteFunc(d.Journal, func(e evenement) bool { deja := vus[e]; vus[e] = true; return deja })
	}
	d.Journal = traduireEvenements(q.l, d.Journal)
	// Frise : du plus ancien au plus récent, alternés.
	pts := append([]evenement(nil), d.Journal...)
	sort.SliceStable(pts, func(i, j int) bool { return pts[i].Le.Before(pts[j].Le) })
	if n := len(pts) - friseDebut - friseFin; n > 0 {
		d.Milieu = n
		pts = slices.Delete(pts, friseDebut, friseDebut+n)
	}
	// Liste : une ligne entière par événement, le texte y tient (SPEC § 595) ;
	// sur l'axe, 130 px par texte.
	longueur := 60
	if d.Liste {
		longueur = 300
	}
	for k, e := range pts {
		// X borné à 6..94 % : sans JavaScript, les textes restent entiers près
		// des bords (avec, mirador.js les range sans chevauchement).
		d.Points = append(d.Points, pointFrise{X: min(94, max(6, pos(e.Le))), Haut: k%2 == 0,
			Heure: e.Le.In(loc).Format(format), Titre: q.T(e.Titre()),
			Txt: raccourcirTexte(e.Texte, longueur), Classe: e.Classe(), Lien: e.Lien})
	}
	// Logs d'erreur des machines de l'incident pendant la fenêtre (20 au
	// plus), rangés par date et pas par heure écrite : un incident passe
	// minuit (revue du 22/12, SPEC § 285).
	for _, m := range inc.Machines {
		if c.opt.Logs == nil || len(d.Logs) >= 20 || len(machines) > 5 { // pas de logs (tests) ou trop de machines
			break
		}
		res, err := c.chercherLogs(ctx, journaux.Requete{Debut: f0.UnixMilli(), Fin: f1.UnixMilli(), Champs: map[string]string{"host": m, "level": "err"},
			Variantes: map[string][]string{"level": niveauxErreur}, Limite: 20})
		if err != nil {
			continue
		}
		for _, l := range res.Lignes {
			d.Logs = append(d.Logs, ligneLogIncident{Heure: time.UnixMilli(l.T).In(loc).Format(format + ":05"), Hote: m, Msg: raccourcirTexte(l.Msg, 300), t: l.T})
		}
	}
	sort.SliceStable(d.Logs, func(i, j int) bool { return d.Logs[i].t < d.Logs[j].t })
	if len(d.Logs) > 20 {
		d.Logs = d.Logs[len(d.Logs)-20:]
	}
	d.Notes = notes
	c.rendre(q, "incident", "Incident "+strconv.FormatInt(inc.ID, 10), "alertes", d)
}

func raccourcirTexte(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func (c *Console) notesIncident(ctx context.Context, i *incident) []noteIncident {
	var out []noteIncident
	numeros, err := json.Marshal(append([]int64{i.ID}, i.Numeros...))
	if err != nil {
		return nil
	}
	rows, err := c.db.QueryContext(ctx, `SELECT le, qui, texte FROM notes_incidents WHERE incident IN (SELECT value FROM json_each(?)) ORDER BY le`, string(numeros))
	if err != nil {
		return nil
	}
	defer rows.Close()
	for rows.Next() {
		var n noteIncident
		var le int64
		if rows.Scan(&le, &n.Qui, &n.Txt) == nil {
			n.Le, n.Qui = time.Unix(le, 0), strings.TrimPrefix(n.Qui, "web:")
			out = append(out, n)
		}
	}
	c.lectureIncomplete(rows.Err(), "notesIncident")
	return out
}

// suivisIncident : action du formulaire → état et note écrite toute seule.
var suivisIncident = map[string][2]string{
	suiviEnCours: {suiviEnCours, "Incident pris en charge"}, suiviClos: {suiviClos, "Incident clos"}, "rouvrir": {suiviEnCours, "Incident rouvert"},
}

// postNoteIncident : ajouter une note, changer l'état (administrateurs).
func (c *Console) postNoteIncident(q *req) {
	ctx := q.r.Context()
	id, _ := strconv.ParseInt(q.r.PathValue("id"), 10, 64)
	lien := "/incidents/" + strconv.FormatInt(id, 10)
	txt := strings.TrimSpace(q.r.PostFormValue("note"))
	suivi, change := suivisIncident[q.r.PostFormValue("action")]
	if txt == "" && !change || len([]rune(txt)) > tailleMaxNote {
		c.retour(q, lien, errors.New("note vide ou trop longue (1 000 caractères au plus)"), "")
		return
	}
	inc := c.incidentPar(ctx, id, q.t)
	if inc == nil {
		c.retour(q, "/incidents", errors.New("incident introuvable"), "")
		return
	}
	id, ok := inc.ID, "note ajoutée"
	err := func() error {
		tx, err := c.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback() //nolint:errcheck // sans effet après Commit
		notes := []string{txt}
		if change {
			ok = "incident : état changé"
			notes = []string{suivi[1], txt}
			if _, err := tx.ExecContext(ctx, `INSERT INTO suivi_incidents(incident, etat, par, le) VALUES (?, ?, ?, ?)
				ON CONFLICT DO UPDATE SET etat = excluded.etat, par = excluded.par, le = excluded.le`, id, suivi[0], q.qui(), q.t.Unix()); err != nil {
				return err
			}
		}
		for _, n := range notes {
			if n == "" {
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO notes_incidents(incident, le, qui, texte) VALUES (?, ?, ?, ?)`, id, q.t.Unix(), q.qui(), n); err != nil {
				return err
			}
		}
		return tx.Commit()
	}()
	if err == nil && suivi[0] == suiviClos {
		ok, err = c.clore(q, inc)
	}
	c.retour(q, lien, err, ok)
}

// clore : un incident clos ferme ses alertes d'un événement passé (SPEC § 606).
// Une panne encore là garde la sienne : le message le dit.
func (c *Console) clore(q *req, inc *incident) (string, error) {
	var ids []int64
	for _, a := range inc.Alertes {
		if a.Fin.IsZero() {
			ids = append(ids, a.ID)
		}
	}
	n, err := c.fermerEvenements(q, ids, "Incident clos")
	switch reste := len(ids) - n; {
	case err != nil:
		return "", err
	case reste > 0:
		return fmt.Sprintf("incident clos ; %d alerte(s) encore en cours, à voir dans la page Alertes", reste), nil
	case n > 0:
		return fmt.Sprintf("incident clos ; %d alerte(s) fermée(s)", n), nil
	}
	return "incident clos", nil
}

// contient : cette alerte fait partie de l'incident.
func (i *incident) contient(id int64) bool {
	return slices.ContainsFunc(i.Alertes, func(a alerteIncident) bool { return a.ID == id })
}
