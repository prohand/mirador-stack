// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/notif"
	"mirador-stack/internal/server/servicesmetier"
	essais "mirador-stack/internal/sondes"
)

// Registre des éléments (SPEC § 55, idée reprise de New Relic « entities ») :
// tout ce que mirador surveille, au même endroit et de la même façon —
// machines, collecteurs, équipements, conteneurs, sondes, services — avec
// leur état et leurs liens. Une seule construction (elementsDuParc), lue
// par la ruche, la page Éléments, les fiches et Ctrl+K : chaque page ne
// refait plus sa propre liste.

// Sortes d'éléments.
const (
	sorteMachine    = "machine"
	sorteCollecteur = "collecteur"
	sorteEquipement = "équipement"
	sorteConteneur  = "conteneur"
	sorteSonde      = "sonde"
	sorteService    = "application"
)

// lienElement : relation vers un autre élément.
type lienElement struct {
	Quoi, Nom, Lien string // « fait partie de », « Domotique », « /applications »
}

// element : un élément surveillé.
type element struct {
	Cle        string // « m:pve1 », « c:vm-docker/ha », « s:HA », « v:Domotique »
	Nom, Sorte string
	Sous       string // petite info (CPU, état, temps de réponse)
	Etat       string // texte
	Classe     string // ok, av, cr, mu, ma (comme la ruche)
	Lien       string // fiche
	Groupe     string // site, machine du conteneur, origine de la sonde
	Liens      []lienElement
	Etiquettes map[string]string // § 59
}

// classesPastille : classe de ruche → classe de pastille.
var classesPastille = map[string]string{"ok": "ok", "av": "attention", "cr": "erreur", "mu": "", "ma": "info"}

// Pastille : classe de pastille de l'état.
func (e element) Pastille() string { return classesPastille[e.Classe] }

// elementsDuParc : tous les éléments, avec leurs liens.
func (c *Console) elementsDuParc(ctx context.Context, parc []ligneParc, t time.Time) []element {
	var out []element
	maint := c.machinesEnMaintenance(ctx, t)
	releves, _ := flotte.RelevesParCollecteur(ctx, c.db)
	types := map[string]string{}
	if ms, err := c.machines(ctx); err == nil {
		for _, m := range ms {
			types[m.Nom] = m.Type
		}
	}
	etiq := c.lireEtiquettes(ctx)
	// Services (et leurs éléments) d'abord : liens « fait partie de ».
	parties := map[string][]string{}
	var etatsServices []servicesmetier.EtatService
	if svcs, err := servicesmetier.Lire(ctx, c.db); err == nil && len(svcs) > 0 {
		r, _ := notif.LireReglages(ctx, c.db)
		var enCours []alertes.Alerte
		if c.opt.Alertes != nil {
			enCours = c.opt.Alertes.EnCours()
		}
		etatsServices = servicesmetier.Calculer(ctx, c.lecteurServices(), enCours, r.ReglesPanne, svcs, t)
		for _, s := range svcs {
			for _, x := range s.Composants {
				k := map[string]string{servicesmetier.Machine: "m:", servicesmetier.Conteneur: "c:", servicesmetier.Sonde: "s:"}[x.Sorte] + x.Nom
				parties[k] = append(parties[k], s.Nom)
			}
		}
	}
	partieDe := func(k string) []lienElement {
		var l []lienElement
		for _, s := range parties[k] {
			l = append(l, lienElement{"fait partie de", s, "/applications"})
		}
		return l
	}
	parMachine := map[string]int{}
	for _, m := range parc {
		e := element{Cle: "m:" + m.Nom, Nom: m.Nom, Sorte: sorteMachine, Etat: m.Etat, Classe: "ok", Lien: "/machines/" + url.PathEscape(m.Nom), Groupe: m.Site}
		if m.CPU != "—" {
			e.Sous = m.CPU + " CPU"
		}
		switch {
		case maint[m.Nom]:
			e.Classe, e.Etat, e.Sous = "ma", "Maintenance", "maintenance"
		case m.Muette:
			e.Classe, e.Sous = "mu", "muette "+strings.TrimPrefix(depuis(m.VuLe*1000), "il y a ")
		case m.ClasseEtat == "erreur":
			e.Classe = "cr"
		case m.ClasseEtat == "attention":
			e.Classe = "av"
		}
		if types[m.Nom] == "collecteur" {
			e.Sorte = sorteCollecteur
		}
		if col, ok := releves[m.Nom]; ok {
			e.Sorte = sorteEquipement
			e.Liens = append(e.Liens, lienElement{"relevé par", col, "/machines/" + url.PathEscape(col)})
		}
		if e.Groupe == "" {
			e.Groupe = "Sans site"
		}
		e.Liens = append(e.Liens, partieDe(e.Cle)...)
		e.Etiquettes = etiq[e.Cle]
		parMachine[m.Nom] = len(out)
		out = append(out, e)
	}
	for _, l := range c.conteneursDuParc(ctx, t) {
		e := element{Cle: "c:" + l.Machine + "/" + l.Nom, Nom: l.Nom, Sorte: sorteConteneur, Etat: l.Etat, Classe: "ok", Groupe: l.Machine,
			Lien: "/containers/" + url.PathEscape(l.Machine) + "/" + url.PathEscape(l.Nom), Sous: l.Etat}
		switch {
		case l.Probleme && l.ClasseEtat == "erreur" || l.ClasseSante == "erreur" || l.OOM:
			e.Classe = "cr"
		case l.Etat != "En marche":
			e.Classe = "mu"
		}
		if l.Sante != "" && l.Etat == "En marche" {
			e.Sous, e.Etat = l.Sante, l.Etat+" · "+l.Sante
		}
		e.Liens = append([]lienElement{{"sur la machine", l.Machine, "/machines/" + url.PathEscape(l.Machine)}}, partieDe(e.Cle)...)
		e.Etiquettes = etiq[e.Cle]
		out = append(out, e)
	}
	if ss, err := flotte.LireSondes(ctx, c.db); err == nil && len(ss) > 0 {
		lues := c.sondesLues(ctx, t)
		for _, s := range ss {
			k := cleSonde(instanceDe(s), s.Nom)
			e := element{Cle: "s:" + s.Nom, Nom: s.Nom, Sorte: sorteSonde + " " + s.Type, Classe: "mu", Etat: "Pas encore d'essai", Sous: "pas d'essai",
				Lien: "/probes/" + url.PathEscape(s.Nom)}
			ms := strconv.FormatFloat(lues["duree"][k].Valeur*1000, 'f', 0, 64) + " ms"
			switch _, _, bilan := etatSondeLue(lues, s); bilan {
			case bilanPause: // SPEC § 244
				e.Etat, e.Sous = "En pause", "en pause"
			case bilanMuette:
				e.Classe, e.Etat, e.Sous = "av", "Sans nouvelles", "sans nouvelles"
			case bilanEchec:
				e.Classe, e.Etat, e.Sous = "cr", "Échec", "échec"
			case bilanLente:
				e.Classe, e.Etat, e.Sous = "av", "Lente · "+ms, "lente · "+ms
			case bilanOK:
				e.Classe, e.Etat, e.Sous = "ok", "OK · "+ms, ms
			}
			if s.Machine != "" { // machine sondée (retour du 20/11 : à montrer en premier)
				e.Liens = append(e.Liens, lienElement{"sonde la machine", s.Machine, "/machines/" + url.PathEscape(s.Machine)})
			}
			if s.Depuis == essais.ServeurLocal {
				e.Groupe = "Sondes depuis le serveur"
				e.Liens = append(e.Liens, lienElement{"faite depuis", "le serveur", ""})
			} else {
				e.Groupe = "Sondes depuis " + s.Depuis
				e.Liens = append(e.Liens, lienElement{"faite depuis", s.Depuis, "/machines/" + url.PathEscape(s.Depuis)})
			}
			e.Liens = append(e.Liens, partieDe(e.Cle)...)
			e.Etiquettes = etiq[e.Cle]
			out = append(out, e)
		}
	}
	for _, s := range etatsServices {
		classe := map[int]string{servicesmetier.OK: "ok", servicesmetier.Degrade: "av", servicesmetier.Panne: "cr"}[s.Etat]
		e := element{Cle: "v:" + s.Nom, Nom: s.Nom, Sorte: sorteService, Etat: s.Texte, Classe: classe, Sous: s.Texte, Groupe: "Applications",
			Lien: "/applications/" + url.PathEscape(s.Nom)}
		for _, x := range s.Composants {
			e.Liens = append(e.Liens, lienElement{"comprend", x.Sorte + " " + x.Nom, ""})
		}
		e.Etiquettes = etiq[e.Cle]
		out = append(out, e)
	}
	return out
}

// --- Page « Éléments » ----------------------------------------------------------------

type donneesElements struct {
	Lignes []element
	Sorte  string
	Compte map[string]int
	Sortes []string
	Filtre string // étiquette « clé=valeur » (§ 59)
	// Grand parc (SPEC § 141) : recherche par nom, pages de elementsParPage.
	Q                  string
	Page, Pages, Total int
	// AvecEtiquettes : au moins une ligne a des étiquettes (sinon la
	// colonne est cachée, SPEC § 250.4).
	AvecEtiquettes     bool
	LienPrec, LienSuiv string
}

// elementCorrespond : la recherche de la page Éléments (SPEC § 250.4)
// cherche chaque mot dans le nom, la sorte, l'état et les éléments liés
// (avant : le nom seulement, et un 2e champ « Filtrer ce tableau » pour
// le reste, qui ne voyait que la page affichée).
func elementCorrespond(e element, q string) bool {
	var b strings.Builder
	b.WriteString(e.Nom + " " + e.Sorte + " " + e.Etat + " " + e.Sous)
	for _, l := range e.Liens {
		b.WriteString(" " + l.Nom)
	}
	texte := strings.ToLower(b.String())
	for _, m := range strings.Fields(strings.ToLower(q)) {
		if !strings.Contains(texte, m) {
			return false
		}
	}
	return true
}

// elementsParPage : lignes par page de la liste des éléments.
const elementsParPage = 200

func (c *Console) pageElements(q *req) {
	ctx := q.r.Context()
	d := donneesElements{Sorte: q.r.URL.Query().Get("sorte"), Filtre: strings.TrimSpace(q.r.URL.Query().Get("etiquette")), Compte: map[string]int{},
		Q: strings.TrimSpace(q.r.URL.Query().Get("q"))}
	d.Q = couperUTF8(d.Q, 100)
	cleF, valF, avecFiltre := strings.Cut(d.Filtre, "=")
	for _, e := range c.elementsDuParc(ctx, c.parcLeger(q), q.t) {
		sorte := strings.SplitN(e.Sorte, " ", 2)[0]
		if avecFiltre && e.Etiquettes[strings.TrimSpace(cleF)] != strings.TrimSpace(valF) {
			continue
		}
		if d.Q != "" && !elementCorrespond(e, d.Q) {
			continue
		}
		d.Compte[sorte]++
		d.Compte[""]++
		if d.Sorte != "" && sorte != d.Sorte {
			continue
		}
		d.Lignes = append(d.Lignes, e)
	}
	sort.SliceStable(d.Lignes, func(i, j int) bool {
		a, b := rangsRuche[d.Lignes[i].Classe], rangsRuche[d.Lignes[j].Classe]
		if a != b {
			return a < b
		}
		return d.Lignes[i].Nom < d.Lignes[j].Nom
	})
	d.Sortes = []string{sorteMachine, sorteCollecteur, sorteEquipement, sorteConteneur, sorteSonde, sorteService}
	// Pages (problèmes en premier : ils sont sur la première).
	d.Total = len(d.Lignes)
	d.Pages = max(1, (d.Total+elementsParPage-1)/elementsParPage)
	d.Page, _ = strconv.Atoi(q.r.URL.Query().Get("page"))
	d.Page = min(max(d.Page, 1), d.Pages)
	debut := (d.Page - 1) * elementsParPage
	d.Lignes = d.Lignes[debut:min(debut+elementsParPage, d.Total)]
	for _, e := range d.Lignes {
		if len(e.Etiquettes) > 0 {
			d.AvecEtiquettes = true
			break
		}
	}
	// Textes produits ici (états, « le serveur », sortes des éléments
	// d'une application) dans la langue de l'interface ; copies, la liste
	// commune (ruche, fiches) reste en français.
	if q.l != i18n.FR {
		for i := range d.Lignes {
			e := &d.Lignes[i]
			e.Etat = q.T(e.Etat) // « Lente · 12 ms », « En marche · sain »…
			e.Liens = liensEnLangue(q.l, e.Liens)
		}
	}
	lien := func(p int) string {
		v := url.Values{}
		for k, x := range map[string]string{"sorte": d.Sorte, "etiquette": d.Filtre, "q": d.Q} {
			if x != "" {
				v.Set(k, x)
			}
		}
		if p > 1 {
			v.Set("page", strconv.Itoa(p))
		}
		if len(v) == 0 {
			return "/items"
		}
		return "/items?" + v.Encode()
	}
	if d.Page > 1 {
		d.LienPrec = lien(d.Page - 1)
	}
	if d.Page < d.Pages {
		d.LienSuiv = lien(d.Page + 1)
	}
	c.rendre(q, "elements", "Éléments", "elements", d)
}

// liensEnLangue : liens d'un élément dans une langue (« le serveur »,
// sorte des éléments d'une application) ; copie, la liste commune reste en
// français. Les noms des éléments restent tels quels.
func liensEnLangue(l i18n.Langue, ls []lienElement) []lienElement {
	if l == i18n.FR {
		return ls
	}
	out := make([]lienElement, len(ls))
	for j, x := range ls {
		switch {
		case x.Quoi == "faite depuis" && x.Lien == "":
			x.Nom = i18n.Message(l, x.Nom) // « le serveur »
		case x.Quoi == "comprend":
			if sorte, nom, ok := strings.Cut(x.Nom, " "); ok {
				x.Nom = i18n.Message(l, sorte) + " " + nom
			}
		}
		out[j] = x
	}
	return out
}
