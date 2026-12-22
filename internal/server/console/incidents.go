// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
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
// première alerte (les notes y sont attachées).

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
	Titre      string
	Alertes    []alerteIncident
	Debut, Fin time.Time // Fin zéro : en cours
	Gravite    string
	Machines   []string
	Services   []string
	Prise      string // « pris en charge par admin à 03:24 »
	DureeTexte string
	// Pour écrire le titre et la prise en charge dans une autre langue
	// (SPEC § 159) : le titre est recalculé, la prise en charge reprise de
	// ses valeurs.
	titreL           func(l i18n.Langue) string
	prisePar, priseA string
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
		i.Prise = i18n.Tf(l, "pris en charge par %s à %s", i.prisePar, i.priseA)
	}
	i.DureeTexte = i18n.Valeur(l, i.DureeTexte)
}

func (i *incident) EnCours() bool { return i.Fin.IsZero() }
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
		ORDER BY active_le DESC LIMIT ?) ORDER BY active_le`, fin.UnixMilli(), debut.UnixMilli(), maxAlertesLues)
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
			cible.prisePar, cible.priseA = strings.TrimPrefix(par, "web:"), time.UnixMilli(ackLe).In(fuseau.Load()).Format("15:04")
			cible.Prise = "pris en charge par " + cible.prisePar + " à " + cible.priseA
		}
	}
	c.lectureIncomplete(rows.Err(), "incidentsDe")
	for _, inc := range tous {
		c.completerIncident(inc, services)
		inc.DureeTexte = inc.Duree(fin)
	}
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
}

func (c *Console) pageIncidents(q *req) {
	d := donneesIncidents{Incidents: c.incidentsDe(q.r.Context(), q.t.Add(-periodeIncidents), q.t)}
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
}

type ligneLogIncident struct {
	Heure, Hote, Msg string
	t                int64 // ms : ordre des lignes
}

// incidentPar : incident qui contient l'alerte id (30 derniers jours).
func (c *Console) incidentPar(ctx context.Context, id int64, t time.Time) *incident {
	for _, i := range c.incidentsDe(ctx, t.Add(-periodeIncidents), t) {
		for _, a := range i.Alertes {
			if a.ID == id {
				return i
			}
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
	fin := inc.Fin
	if fin.IsZero() {
		fin = q.t
	}
	// Fenêtre de la frise : 30 min avant (les changements qui ont précédé),
	// 5 min après.
	f0, f1 := inc.Debut.Add(-30*time.Minute), fin.Add(5*time.Minute)
	loc := fuseau.Load()
	d.DebutFrise, d.FinFrise = f0.In(loc).Format("15:04"), f1.In(loc).Format("15:04")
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
	notes := c.notesIncident(ctx, inc.ID)
	for _, e := range c.journalEvenements(ctx, filtreEvenements{Debut: f0, Fin: f1, SansAuto: true, Max: 300}) {
		garder := ids[e.Lien] || (e.Machine != "" && machines[e.Machine] && e.Type != evReglage) || e.Objet == "incident "+strconv.FormatInt(inc.ID, 10)
		if garder {
			d.Journal = append(d.Journal, e)
		}
	}
	d.Journal = traduireEvenements(q.l, d.Journal)
	// Frise : 14 points au plus, du plus ancien au plus récent, alternés.
	pts := append([]evenement(nil), d.Journal...)
	sort.SliceStable(pts, func(i, j int) bool { return pts[i].Le.Before(pts[j].Le) })
	if len(pts) > 14 {
		pts = pts[len(pts)-14:]
	}
	for k, e := range pts {
		// X borné à 6..94 % : sans JavaScript, les textes restent entiers près
		// des bords (avec, mirador.js les range sans chevauchement).
		d.Points = append(d.Points, pointFrise{X: min(94, max(6, pos(e.Le))), Haut: k%2 == 0,
			Heure: e.Le.In(loc).Format("15:04"), Titre: q.T(e.Titre()),
			Txt: raccourcirTexte(e.Texte, 60), Classe: e.Classe(), Lien: e.Lien})
	}
	// Logs d'erreur des machines de l'incident pendant la fenêtre (20 au
	// plus), rangés par date et pas par heure écrite : un incident passe
	// minuit (revue du 22/12, SPEC § 285).
	format := "15:04:05"
	if f0.In(loc).YearDay() != f1.In(loc).YearDay() {
		format = "02/01 15:04:05"
	}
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
			d.Logs = append(d.Logs, ligneLogIncident{Heure: time.UnixMilli(l.T).In(loc).Format(format), Hote: m, Msg: raccourcirTexte(l.Msg, 300), t: l.T})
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

func (c *Console) notesIncident(ctx context.Context, id int64) []noteIncident {
	var out []noteIncident
	rows, err := c.db.QueryContext(ctx, `SELECT le, qui, texte FROM notes_incidents WHERE incident = ? ORDER BY le`, id)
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

// postNoteIncident : ajouter une note (administrateurs).
func (c *Console) postNoteIncident(q *req) {
	id, _ := strconv.ParseInt(q.r.PathValue("id"), 10, 64)
	lien := "/incidents/" + strconv.FormatInt(id, 10)
	txt := strings.TrimSpace(q.r.PostFormValue("note"))
	if txt == "" || len([]rune(txt)) > tailleMaxNote {
		c.retour(q, lien, errors.New("note vide ou trop longue (1 000 caractères au plus)"), "")
		return
	}
	if c.incidentPar(q.r.Context(), id, q.t) == nil {
		c.retour(q, "/incidents", errors.New("incident introuvable"), "")
		return
	}
	_, err := c.db.ExecContext(q.r.Context(), `INSERT INTO notes_incidents(incident, le, qui, texte) VALUES (?, ?, ?, ?)`, id, q.t.Unix(), q.qui(), txt)
	c.retour(q, lien, err, "note ajoutée")
}
