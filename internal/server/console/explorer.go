// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"mirador-stack/internal/i18n"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Explorer (demande du 04/12, SPEC § 149) : une requête PromQL libre, tracée
// sur une période, avec les valeurs du moment. Sert à regarder une série
// sans créer de tableau (ex. temps de calcul du serveur par partie).
//   - Administrateurs seulement (comme l'éditeur de panneaux) ;
//   - désactivée par défaut : case dans Réglages › Interface ; décochée, la
//     page et ses données répondent 404 et l'entrée du menu disparaît ;
//   - même lecteur que les tableaux : langage restreint (fonctions permises),
//     points chargés et durée bornés, une seule file de requêtes ; rien
//     n'est écrit (aucun état gardé, pas d'audit des requêtes lues).

// Limites des champs (mêmes que l'éditeur de panneau).
const (
	explorerExprMax    = 4096
	explorerLegendeMax = 200
	explorerValeursMax = 50 // lignes du tableau des valeurs du moment
)

// exemplesExplorer : requêtes proposées sous le champ (un clic les charge).
var exemplesExplorer = []struct{ Titre, Expr, Legende, Unite string }{
	{"Temps de calcul du serveur, par partie", `100 * sum by (partie) (rate(mirador_serveur_temps_secondes_total{job="mirador"}[15m]))`, "{{partie}}", "percent"},
	{"Charge CPU par machine", `100 * (1 - avg by (instance) (rate(node_cpu_seconds_total{mode="idle"}[$__rate_interval])))`, "{{instance}}", "percent"},
	{"Mémoire disponible par machine", `node_memory_MemAvailable_bytes`, "{{instance}}", "bytes"},
}

func (c *Console) routesExplorer() {
	c.mux.HandleFunc("GET /explorer", c.admin(c.pageExplorer))
	c.mux.HandleFunc("GET /explorer/data", c.admin(c.donneesExplorer))
}

// explorerActif : case cochée dans Réglages › Interface.
func (c *Console) explorerActif() bool {
	r := c.interfaceCourante.Load()
	return r != nil && r.Explorer
}

// requeteExplorer : ce que demande l'adresse de la page.
type requeteExplorer struct {
	Expr, Legende, Unite, Periode string
	Duree                         time.Duration
}

// lireRequeteExplorer : champs bornés ; période parmi celles des tableaux
// (6 h par défaut) ; unité parmi les unités connues (sinon : nombre).
func lireRequeteExplorer(v url.Values) requeteExplorer {
	r := requeteExplorer{Expr: strings.TrimSpace(v.Get("expr")), Legende: strings.TrimSpace(v.Get("legende")),
		Unite: v.Get("unite"), Periode: v.Get("periode")}
	if len(r.Expr) > explorerExprMax {
		r.Expr = r.Expr[:explorerExprMax]
	}
	if len(r.Legende) > explorerLegendeMax {
		r.Legende = r.Legende[:explorerLegendeMax]
	}
	if !slices.Contains(periodesProposees, r.Periode) {
		r.Periode = "6h"
	}
	r.Duree, _ = lirePeriode(r.Periode)
	if !slices.ContainsFunc(unitesProposees, func(u uniteProposee) bool { return u.Code == r.Unite }) {
		r.Unite = ""
	}
	return r
}

// valeurs : paramètres de l'adresse (liens des périodes, données de la courbe).
func (r requeteExplorer) valeurs(periode string) url.Values {
	v := url.Values{"expr": {r.Expr}, "periode": {periode}}
	if r.Legende != "" {
		v.Set("legende", r.Legende)
	}
	if r.Unite != "" {
		v.Set("unite", r.Unite)
	}
	return v
}

type valeurExplorer struct {
	Serie, Valeur string
}

type donneesExplorer struct {
	Desactive   bool
	R           requeteExplorer
	Periodes    []lienPeriode
	Unites      []uniteProposee
	Courbe      string // adresse des données de la courbe (vide : rien à tracer)
	Erreur      string
	Explication string
	UniteAuto   bool // unité devinée d'après la requête (aucune choisie)
	Valeurs     []valeurExplorer
	NbSeries    int
	Choix       []ongletPage // requêtes de la courbe d'où l'on vient, s'il y en a plusieurs
	Metriques   []string     // noms proposés pendant la saisie
	Exemples    []string     // adresses des exemples
	Titres      []string     // titres des exemples (même ordre)
}

func (c *Console) pageExplorer(q *req) {
	if !c.explorerActif() {
		c.rendreCode(q, http.StatusNotFound, "explorer", "Explorer", "explorer", donneesExplorer{Desactive: true})
		return
	}
	ctx := q.r.Context()
	v, choix := c.requeteDeCourbe(q)
	r := lireRequeteExplorer(v)
	d := donneesExplorer{R: r, Choix: choix}
	// Noms des unités : traduits sur une copie (la liste est partagée).
	for _, u := range unitesProposees {
		d.Unites = append(d.Unites, uniteProposee{Code: u.Code, Nom: q.T(u.Nom)})
	}
	for _, p := range periodesProposees {
		d.Periodes = append(d.Periodes, lienPeriode{Texte: q.V(dureeFr(p)), URL: "/explorer?" + r.valeurs(p).Encode(), Actif: p == r.Periode})
	}
	for _, e := range exemplesExplorer {
		x := requeteExplorer{Expr: e.Expr, Legende: e.Legende, Unite: e.Unite}
		d.Exemples = append(d.Exemples, "/explorer?"+x.valeurs(r.Periode).Encode())
		d.Titres = append(d.Titres, q.T(e.Titre))
	}
	for _, m := range c.metriquesRecues(ctx, q.t) {
		d.Metriques = append(d.Metriques, m.Nom)
	}
	if r.Expr != "" {
		c.remplirExplorer(ctx, &d, q.t, q.l)
	}
	c.rendre(q, "explorer", "Explorer", "explorer", d)
}

// requeteDeCourbe : « Ouvrir dans Explorer » d'une courbe (SPEC § 584).
// L'adresse est celle de la courbe (?tableau=&panneau=&filtres) ; elle devient
// une requête, filtres remplacés. Sinon : l'adresse telle quelle.
func (c *Console) requeteDeCourbe(q *req) (url.Values, []ongletPage) {
	v := q.r.URL.Query()
	if v.Get("tableau") == "" || v.Get("expr") != "" {
		return v, nil
	}
	p, vals, periode, _, err := c.courbeDemandee(q)
	if err != nil || len(p.Requetes) == 0 {
		return url.Values{}, nil
	}
	i, _ := strconv.Atoi(v.Get("requete"))
	if i < 0 || i >= len(p.Requetes) {
		i = 0
	}
	var choix []ongletPage
	if len(p.Requetes) > 1 {
		for j, x := range p.Requetes {
			w := url.Values{}
			for k := range v {
				w.Set(k, v.Get(k))
			}
			w.Set("requete", strconv.Itoa(j))
			nom := x.Legende
			if nom == "" || strings.Contains(nom, "{{") {
				nom = q.Tf("Requête %s", x.ID)
			}
			choix = append(choix, ongletPage{Titre: nom, Href: "/explorer?" + w.Encode(), Actif: j == i})
		}
	}
	x := p.Requetes[i]
	return url.Values{"expr": {remplacerFiltres(x.Expr, vals)}, "legende": {x.Legende}, "unite": {p.Unite}, "periode": {periode}}, choix
}

// remplirExplorer : vérification (erreur), explication, unité devinée,
// valeurs du moment (les plus hautes d'abord) et courbe. Textes dans la
// langue l (SPEC § 159).
func (c *Console) remplirExplorer(ctx context.Context, d *donneesExplorer, t time.Time, l i18n.Langue) {
	r := &d.R
	finale := substituer(r.Expr, map[string]string{}, pasPour(r.Duree), r.Duree)
	arbre, err := alertes.AnalyserExpr(finale)
	if err != nil {
		d.Erreur = erreurLisibleL(l, err)
		return
	}
	d.Explication = expliquerL(l, arbre)
	if r.Unite == "" {
		if u := proposerUnite(arbre); u != "" {
			r.Unite, d.UniteAuto = u, true
		}
	}
	ech, err := c.instant(ctx, finale, t)
	if err != nil {
		d.Erreur = erreurLisibleL(l, err)
		return
	}
	sort.SliceStable(ech, func(i, j int) bool { return ech[i].Valeur > ech[j].Valeur })
	d.NbSeries = len(ech)
	for _, e := range ech {
		if len(d.Valeurs) >= explorerValeursMax {
			break
		}
		d.Valeurs = append(d.Valeurs, valeurExplorer{Serie: nomSerie(e.Etiquettes), Valeur: i18n.Valeur(l, formater(e.Valeur, r.Unite, nil))})
	}
	d.Courbe = "/explorer/data?" + r.valeurs(r.Periode).Encode()
}

// donneesExplorer : JSON de la courbe (format des tableaux, graphes.js).
func (c *Console) donneesExplorer(q *req) {
	if !c.explorerActif() {
		q.w.WriteHeader(http.StatusNotFound)
		ecrireCourbe(q, jsonCourbe{Erreur: q.T("Explorer désactivé (Réglages › Fonctions)")})
		return
	}
	r := lireRequeteExplorer(q.r.URL.Query())
	if r.Expr == "" {
		q.w.WriteHeader(http.StatusBadRequest)
		ecrireCourbe(q, jsonCourbe{Erreur: q.T("requête vide")})
		return
	}
	c.ecrireCourbeSimple(q, Requete{ID: "A", Expr: r.Expr, Legende: r.Legende}, r.Unite, r.Duree)
}
