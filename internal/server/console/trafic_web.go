// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/traficweb"
)

// Page « Trafic web » (SPEC § 219, lot 1) : ce que reçoivent les serveurs
// web et proxys (nginx, Traefik, Caddy, Apache, HAProxy, Nginx Proxy
// Manager), d'après leurs journaux d'accès lus par les agents.
//
// Tout vient des compteurs par minute envoyés par les agents
// (mirador_web_*) : 8 requêtes par ouverture de page (3 courbes, 4 totaux
// sur la période, l'état des sources), par le lecteur restreint de
// l'interface. Les totaux passent par le cache de c.instant (20 s).
//
// Module « à activer » (SPEC § 219.8) : décoché, la page répond 404 et
// rien n'est lu ; les agents ne lisent aucun journal d'accès.
//
// Droits : lecture pour la page (pas les comptes limités à un site) ;
// administrateur pour les cases « Suivi », l'exclusion d'une machine et
// l'effacement des données.
//
// Trois pages (demande du 14/12 « c'est le bazar », SPEC § 219.15) :
//   - /web-traffic : ce qui se passe (chiffres, courbes, sites,
//     classements), avec un bandeau d'une ligne si des sources sont à
//     corriger ;
//   - /web-traffic/sources : les journaux trouvés, en un seul tableau, ce
//     qu'il faut corriger, les machines, les pages de métriques ;
//   - /settings/web-traffic : chemins et adresses, ce qui est gardé,
//     effacement.

// periodeTW : une période proposée.
type periodeTW struct {
	Cle, Nom string
	Duree    time.Duration
	// Pas : un point de courbe ; Fenetre : fenêtre de rate (au moins deux
	// relevés de l'agent, toutes les 30 s).
	Pas     time.Duration
	Fenetre string
	// Total : fenêtre PromQL des totaux de la période. Au-delà d'une heure,
	// sous-requête (un point par pas, comme la page Bande passante) : le
	// lecteur de l'interface lit 500 000 points au plus par requête ; en
	// brut, 7 jours = 20 160 points par série (un relevé toutes les 30 s),
	// soit 24 séries seulement. Prix : à une remise à zéro d'un compteur
	// (agent redémarré), les requêtes d'un pas au plus ne sont pas comptées.
	Total string
}

var periodesTW = []periodeTW{
	{"15min", "15 min", 15 * time.Minute, 30 * time.Second, "2m", "15m"},
	{"1h", "1 h", time.Hour, time.Minute, "2m", "1h"},
	// 24 h et 7 j : lus pas par pas (lireParPasTW) ; Fenetre et Total
	// ne servent pas.
	{"24h", "24 h", 24 * time.Hour, 10 * time.Minute, "10m", "24h"},
	{"7j", "7 j", 7 * 24 * time.Hour, time.Hour, "1h", "7d"},
}

const (
	periodeTWDefaut = "1h"
	// sitesTWMax : lignes du tableau des sites (50 sites par machine chez
	// l'agent ; au-delà, « autres »).
	sitesTWMax = 100
	// lentTW : p95 montré en orange au-delà (SPEC § 219.4 : seuil d'alerte
	// proposé, 800 ms).
	lentTW = 0.8
)

// Requêtes (%[1]s : sélecteur des filtres ; %[2]s : fenêtre).
const (
	exprTWCourbe = `sum by (classe) (rate(mirador_web_requetes_total%[1]s[%[2]s])) * 60`
	// Seaux de durée : lus une seule fois par courbe et par total ; médiane
	// et p95 (du parc et de chaque site) calculés ici (quantileSeaux),
	// comme histogram_quantile (SPEC § 219.11).
	exprTWSeauxCourbe = `sum by (le) (rate(mirador_web_duree_secondes_bucket%[1]s[%[2]s]))`
	// topk : le lecteur renvoie 2 000 séries au plus (≈ 330 sites × 6 classes).
	exprTWSites  = `topk(1900, sum by (instance, site, serveur, classe) (increase(mirador_web_requetes_total%[1]s[%[2]s])))`
	exprTWOctets = `topk(1900, sum by (instance, site, serveur, sens) (increase(mirador_web_octets_total%[1]s[%[2]s])))`
	// Plus de 2 000 séries (≈ 160 sites avec durées) : refusé par le lecteur,
	// p95 des sites montré « — » (le reste de la page est là).
	exprTWSeaux   = `sum by (instance, site, serveur, le) (increase(mirador_web_duree_secondes_bucket%[1]s[%[2]s]))`
	exprTWSources = `max by (instance, source, serveur, format, etat, duree, hote) (last_over_time(mirador_web_source_info[5m]))`
	exprTWLignes  = `sum by (instance, source, resultat) (increase(mirador_web_source_lignes_total[1h]))`
)

// kpiTW : une carte chiffrée.
type kpiTW struct {
	Titre, Valeur, Unite, Bas string
	Rouge                     bool
	Ecart                     string // par rapport à la veille (SPEC § 440)
}

// ligneSiteTW : une ligne du tableau des sites.
type ligneSiteTW struct {
	Rang                                 int
	Site, Serveur, Machine, Lien         string
	Requetes, P95, Envoye, Recu, Erreurs string
	Codes                                template.HTML
	TCP, Lent, ErreursHautes, SansDurees bool
	Ecart                                string // par rapport à la veille (SPEC § 440)
	LienErreurs                          string
	total                                float64
}

// sourceTW : une source de journal d'une machine.
type sourceTW struct {
	Source, Libelle, Serveur, Format string
	CleServeur                       string // nginx, apache… (Serveur : nom affiché)
	Etat, Texte                      string // etat : lu, attente, illisible, droits, format, ignoree
	TexteCourt                       string // état en quelques mots (tableau de la page Sources)
	Lignes, Illisibles               string
	Suivi                            bool
	Duree, Hote                      bool    // le journal donne la durée, le nom du site
	FormatPerso                      string  // format saisi (lot 4)
	Aide                             *aideTW // réglage conseillé, si quelque chose manque
}

// machineTW : sources d'une machine (carte « Sources trouvées »).
type machineTW struct {
	ID          int64
	Nom, Lien   string
	Exclue      bool
	AgentAncien bool
	Sources     []sourceTW
	Replis      []repliTW // pages de métriques (lot 4)
}

type donneesTW struct {
	Desactive           bool
	Classes             [][2]string // légende : 2xx, 3xx, 4xx, 5xx
	Periodes            []lienFlux
	Periode, NomPeriode string
	Machine, Serveur    string
	Site, LienSansSite  string
	Machines, Serveurs  []string
	Champs              [][2]string // champs cachés des filtres
	Kpis                []kpiTW
	CourbeRequetes      template.HTML
	CourbeLatence       template.HTML
	AutresClasses       bool // tcp ou « autre » dans la courbe
	Sites               []ligneSiteTW
	SitesCaches         int
	Sources             []machineTW
	Resume              resumeSourcesTW // bandeau de la page et onglet « Sources »
	Onglet              ongletsTW
	Vide                bool
	Erreur              string
	ARegarder           []regarderTW // SPEC § 440
	Fragment            string       // adresse rechargée en fond, toutes les Auto secondes
	Auto                int
	Quand               string // « hier à la même heure »…
	Ecart               string // toutes les requêtes, par rapport à la veille
	Erreurs24h          bool   // réponses 5xx gardées 24 h
	Retour              string // adresse de la page (retour des formulaires)
	Direct              *donneesDirectTW
	Classements         *classementsTW // lot 3 : classements horaires
	// Réglage « Chemins, adresses et requêtes » (carte des administrateurs).
	SansDetail    bool
	Adresses      string // "", masquees, aucune
	ChoixAdresses [][2]string
	// Lot 4 : exemple du champ « Format personnalisé ».
	ExempleFormat string
}

func (c *Console) routesTraficWeb() {
	c.mux.HandleFunc("GET /web-traffic", c.lecture(c.pageTraficWeb))
	c.mux.HandleFunc("GET /fragments/web-traffic", c.lecture(c.fragmentTraficWeb))
	c.mux.HandleFunc("GET /web-traffic/sources", c.lecture(c.pageSourcesTW))
	c.mux.HandleFunc("GET /web-traffic/requests", c.lecture(c.pageRequetesTW))
	c.mux.HandleFunc("GET /web-traffic/requests/live", c.lecture(c.fluxRequetesTW))
	c.mux.HandleFunc("GET /settings/web-traffic", c.lecture(c.pageReglagesTW))
	c.mux.HandleFunc("POST /web-traffic/source", c.admin(c.postSourceTW))
	c.mux.HandleFunc("POST /web-traffic/machine", c.admin(c.postMachineTW))
	c.mux.HandleFunc("POST /web-traffic/erase", c.admin(c.postEffacerTW))
	c.mux.HandleFunc("GET /web-traffic/live", c.lecture(c.fluxDirectTW))
	c.mux.HandleFunc("POST /web-traffic/detail", c.admin(c.postDetailTW))
	c.mux.HandleFunc("POST /web-traffic/mask-history", c.admin(c.postMasquerTW))
	c.mux.HandleFunc("POST /web-traffic/format", c.admin(c.postFormatTW))
	c.mux.HandleFunc("POST /web-traffic/fallback", c.admin(c.postRepliTW))
}

// traficWebActif : module « Trafic web » coché (Réglages › Interface ›
// Modules) ; décoché par défaut.
func (c *Console) traficWebActif() bool { return !c.modulesCaches()[traficweb.CleModule] }

func (c *Console) pageTraficWeb(q *req) {
	if !c.traficWebActif() {
		c.rendreCode(q, http.StatusNotFound, "trafic-web", "Trafic web", "trafic-web", donneesTW{Desactive: true})
		return
	}
	c.rendre(q, "trafic-web", "Trafic web", "trafic-web", c.donneesTraficWeb(q))
}

// fragmentTraficWeb : chiffres, courbes et sites, rechargés toutes les
// minutes sur 15 min et 1 h (SPEC § 440). Ni carte ni classements : ils ne
// changent qu'une fois par heure.
func (c *Console) fragmentTraficWeb(q *req) {
	if !c.traficWebActif() {
		q.w.WriteHeader(http.StatusNoContent)
		return
	}
	c.gab(q.l).executer(q.w, http.StatusOK, "trafic-web-fragment", Page{CSRF: q.s.CSRF, Admin: q.admin(), D: c.donneesTraficWebV(q, q.r.URL.Query(), true)})
}

// filtreTW : valeur d'un filtre de l'adresse (bornée ; échappée à l'usage).
func filtreTW(v url.Values, cle string) string {
	s := strings.TrimSpace(v.Get(cle))
	if len(s) > 200 || strings.ContainsAny(s, "\x00\n\r") {
		return ""
	}
	return s
}

// lienTW : adresse de la page avec un paramètre changé.
func lienTW(v url.Values, cle, val string) string {
	w := url.Values{}
	for _, k := range []string{"periode", "machine", "serveur", "site"} {
		if x := v.Get(k); x != "" {
			w.Set(k, x)
		}
	}
	if val == "" {
		w.Del(cle)
	} else {
		w.Set(cle, val)
	}
	if len(w) == 0 {
		return "/web-traffic"
	}
	return "/web-traffic?" + w.Encode()
}

func (c *Console) donneesTraficWeb(q *req) donneesTW {
	return c.donneesTraficWebV(q, q.r.URL.Query(), true)
}

// donneesTraficWebV : données de la page pour des filtres donnés (aussi
// l'onglet « Trafic web » d'une machine, sans les classements).
func (c *Console) donneesTraficWebV(q *req, v url.Values, avecClassements bool) donneesTW {
	d := donneesTW{Machine: filtreTW(v, "machine"), Serveur: filtreTW(v, "serveur"), Site: filtreTW(v, "site"),
		Classes: [][2]string{{"2", "2xx"}, {"3", "3xx"}, {"4", "4xx"}, {"5", "5xx"}}}
	choix := v.Get("periode")
	p := periodesTW[1]
	for _, x := range periodesTW {
		if x.Cle == choix || (choix == "" && x.Cle == periodeTWDefaut) {
			p = x
		}
	}
	d.Periode, d.NomPeriode = p.Cle, q.V(p.Nom)
	enDirect := choix == periodeDirectTW
	if enDirect {
		d.Periode, d.NomPeriode = periodeDirectTW, q.T("En direct")
	}
	d.Periodes = append(d.Periodes, lienFlux{"● " + q.T("En direct"), lienTW(v, "periode", periodeDirectTW), enDirect})
	for _, x := range periodesTW {
		d.Periodes = append(d.Periodes, lienFlux{q.V(x.Nom), lienTW(v, "periode", x.Cle), !enDirect && x.Cle == p.Cle})
	}
	d.Retour = lienTW(v, "", "")
	d.Onglet = ongletsTW{Actif: "trafic", LienTrafic: d.Retour, LienSources: "/web-traffic/sources", LienRequetes: "/web-traffic/requests"}
	if d.Machine != "" {
		d.Onglet.LienSources += "?machine=" + url.QueryEscape(d.Machine)
		d.Onglet.LienRequetes += "?machine=" + url.QueryEscape(d.Machine)
	}
	d.LienSansSite = lienTW(v, "site", "")
	for _, k := range []string{"periode", "site"} {
		if x := v.Get(k); x != "" {
			d.Champs = append(d.Champs, [2]string{k, x})
		}
	}
	ctx := q.r.Context()
	sel := selecteurTW(d.Machine, d.Serveur, d.Site)

	// Sources : listes des filtres et carte « Sources trouvées ».
	c.sourcesTW(ctx, q, &d)
	if enDirect {
		c.vueDirectTW(q, &d, v)
		return d
	}

	// Points alignés sur le pas : la même grille que le lecteur.
	fin := q.t.Truncate(p.Pas)
	debut := fin.Add(-p.Duree)
	m := c.mesuresTW(ctx, p, sel, debut, fin, avecClassements)
	if m.err != nil {
		d.Erreur = m.err.Error()
		return d
	}
	lignes := rangerSitesTW(m.sites, m.octets, m.seaux)
	// Classements horaires (gardés 30 jours : montrés même sans compteurs
	// récents).
	if avecClassements {
		d.Classements = c.classementsHeuresTW(q, &d, p)
	}
	if avecClassements {
		if reg, err := traficweb.Lire(ctx, c.db); err == nil {
			d.Erreurs24h = reg.Erreurs24h && !reg.SansDetail
		}
		d.comparerTW(q, p, v, lignes, m.avant)
		if p.Duree <= time.Hour {
			d.Auto, d.Fragment = 60, "/fragments"+lienTW(v, "", "")
		}
	}
	if len(lignes) == 0 {
		d.Vide = true
		return d
	}

	// Courbes.
	grille := grilleTW(debut, fin, p.Pas)
	piles := empilerTW(m.req, grille)
	d.AutresClasses = slices.ContainsFunc(piles, func(p pileTW) bool { return p.Classe == "autre" })
	d.CourbeRequetes = svgEmpileTW(q, grille, piles)
	d.CourbeLatence = svgLatenceTW(q, grille, latenceTW(m.seauxCourbe))

	// Cartes chiffrées.
	var tot, c4, c5, nHTTP, env, rec float64
	for _, l := range lignes {
		tot += l.total
		env += l.env
		rec += l.rec
		if !l.TCP {
			nHTTP += l.total
			c4 += l.parClasse["4xx"]
			c5 += l.parClasse["5xx"]
		}
	}
	pointe, quand := pointeTW(grille, piles)
	bas := ""
	if pointe > 0 {
		bas = q.Tf("pointe : %s req/min à %s", nombreCourt(pointe), quandTW(quand, p.Duree))
	}
	val, unite := nombreUniteTW(tot)
	d.Kpis = append(d.Kpis, kpiTW{Titre: q.Tf("Requêtes sur %s", d.NomPeriode), Valeur: val, Unite: unite, Bas: bas, Ecart: d.Ecart})
	k := kpiTW{Titre: q.T("Erreurs serveur (5xx)"), Valeur: "—"}
	if nHTTP > 0 {
		k.Valeur, k.Unite = pourcentTW(c5/nHTTP), "%"
		k.Bas = q.Tf("erreurs client (4xx) : %s %%", pourcentTW(c4/nHTTP))
		k.Rouge = c5/nHTTP > 0.05
	}
	d.Kpis = append(d.Kpis, k)
	k = kpiTW{Titre: q.T("Temps de réponse p95"), Valeur: "—", Bas: q.T("durée absente des journaux")}
	global := map[float64]float64{}
	for _, e := range m.seaux {
		if le, err := strconv.ParseFloat(e.Etiquettes.Get("le"), 64); err == nil && !math.IsNaN(e.Valeur) {
			global[le] += e.Valeur
		}
	}
	if g95 := quantileSeaux(0.95, global); !math.IsNaN(g95) {
		k.Valeur, k.Unite = msTW(g95)
		k.Bas = ""
		if g50 := quantileSeaux(0.5, global); !math.IsNaN(g50) {
			a, b := msTW(g50)
			k.Bas = q.Tf("médiane %s %s", a, b)
		}
	}
	d.Kpis = append(d.Kpis, k)
	ve, ue := octetsUniteTW(env)
	d.Kpis = append(d.Kpis, kpiTW{Titre: q.T("Volume envoyé"), Valeur: ve, Unite: ue, Bas: q.Tf("reçu : %s", tailleLisible(int64(rec)))})

	// Tableau des sites.
	if len(lignes) > sitesTWMax {
		d.SitesCaches = len(lignes) - sitesTWMax
		lignes = lignes[:sitesTWMax]
	}
	for i := range lignes {
		l, site := &lignes[i], lignes[i].Site
		l.Rang = i + 1
		l.Lien = lienTW(v, "site", l.Site)
		l.Requetes = nombreCourt(l.total)
		l.Envoye = tailleLisible(int64(l.env))
		l.Recu = tailleLisible(int64(l.rec))
		if l.Site == "autres" {
			l.Site = q.T("autres (au-delà de 50 sites)")
			l.Lien = ""
		} else if l.Site == "-" {
			l.Site = q.T("sans nom")
		}
		if l.TCP {
			l.Codes = ""
		} else {
			l.Codes = barreCodesTW(l.parClasse, l.total)
			if e := l.parClasse["5xx"]; l.total > 0 && e/l.total > 0.05 {
				l.ErreursHautes = true
				l.Erreurs = "5xx " + pourcentTW(e/l.total) + " %"
				if d.Erreurs24h {
					l.LienErreurs = "/web-traffic/requests?" + url.Values{"site": {site}, "machine": {l.Machine}, "vue": {"24h"}}.Encode()
				}
			}
		}
		if math.IsNaN(l.p95) {
			l.P95, l.SansDurees = "—", true
		} else {
			a, b := msTW(l.p95)
			l.P95, l.Lent = a+" "+b, l.p95 > lentTW
		}
		l.Serveur = nomServeurTW(l.Serveur)
		d.Sites = append(d.Sites, l.ligneSiteTW)
	}
	return d
}

// mesuresLuesTW : résultats bruts des requêtes d'une période et de ses
// filtres (5 lectures), gardés en cache.
type mesuresLuesTW struct {
	sites, octets, seaux []alertes.Echantillon
	avant                []alertes.Echantillon // période de comparaison
	req, seauxCourbe     []alertes.Courbe
	err                  error
	incomplet            bool // une lecture n'a pas été faite (page quittée, serveur occupé)
}

type entreeTW struct {
	m      *mesuresLuesTW
	expire time.Time
}

// cacheTW : 60 s par (période, filtres) ; 25 s pour 15 min (la courbe
// avance d'un point toutes les 30 s). 32 entrées au plus.
type cacheTW struct {
	mu sync.Mutex
	m  map[string]entreeTW
}

func (c *Console) mesuresTW(ctx context.Context, p periodeTW, sel string, debut, fin time.Time, avecAvant bool) *mesuresLuesTW {
	cle := p.Cle + sel + strconv.FormatInt(fin.Unix(), 10)
	if avecAvant {
		cle += "+"
	}
	c.cacheTW.mu.Lock()
	if e, ok := c.cacheTW.m[cle]; ok && time.Now().Before(e.expire) {
		c.cacheTW.mu.Unlock()
		return e.m
	}
	c.cacheTW.mu.Unlock()
	m := &mesuresLuesTW{}
	if c.lecteur == nil {
		m.err = errors.New("métriques indisponibles")
		return m
	}
	instant := func(expr string) []alertes.Echantillon {
		es, err := c.lecteur.Instant(ctx, expr, fin)
		if err != nil && m.err == nil && strings.HasPrefix(expr, "topk") {
			m.err = err // totaux des sites : sans eux, rien à montrer
		}
		m.incomplet = m.incomplet || lecturePassagere(ctx, err)
		return es
	}
	plage := func(expr string) []alertes.Courbe {
		cs, _, err := c.lecteur.Plage(ctx, expr, debut, fin, p.Pas)
		m.incomplet = m.incomplet || lecturePassagere(ctx, err)
		return cs
	}
	if p.Duree >= 24*time.Hour {
		c.lireParPasTW(ctx, m, p, sel, debut, fin)
	} else {
		m.sites = instant(fmt.Sprintf(exprTWSites, sel, p.Total))
	}
	if m.err == nil && p.Duree < 24*time.Hour {
		m.octets = instant(fmt.Sprintf(exprTWOctets, sel, p.Total))
		m.seaux = instant(fmt.Sprintf(exprTWSeaux, sel, p.Total))
		m.req = plage(fmt.Sprintf(exprTWCourbe, sel, p.Fenetre))
		m.seauxCourbe = plage(fmt.Sprintf(exprTWSeauxCourbe, sel, p.Fenetre))
	}
	if m.err == nil && avecAvant {
		m.avant = c.avantTW(ctx, m, p, sel, debut, fin)
	}
	// Erreur (serveur occupé, requête annulée), même sur une lecture
	// secondaire : pas gardée en cache.
	if m.err == nil && !m.incomplet && ctx.Err() == nil {
		garde := 60 * time.Second
		if p.Duree <= 15*time.Minute {
			garde = 25 * time.Second
		}
		c.cacheTW.mu.Lock()
		if c.cacheTW.m == nil || len(c.cacheTW.m) >= 32 {
			c.cacheTW.m = map[string]entreeTW{}
		}
		c.cacheTW.m[cle] = entreeTW{m: m, expire: time.Now().Add(garde)}
		c.cacheTW.mu.Unlock()
	}
	return m
}

// Longues périodes (24 h, 7 j) : une lecture par famille, un point par pas
// (increase sur des fenêtres qui ne se chevauchent pas : chaque point brut
// est lu une fois). Totaux = somme des pas ; courbes = somme des sites.
// Mesure du 13/12 (10 machines × 5 sites, 7 j) : 4,6 s et 1,8 Go alloués
// avec des totaux et des courbes lus à part ; 1,3 s et 118 Mo ainsi.
const (
	exprTWReqParPas    = `sum by (instance, site, serveur, classe) (increase(mirador_web_requetes_total%[1]s[%[2]s]))`
	exprTWSeauxParPas  = `sum by (instance, site, serveur, le) (increase(mirador_web_duree_secondes_bucket%[1]s[%[2]s]))`
	exprTWOctetsParPas = `sum by (instance, site, serveur, sens) (increase(mirador_web_octets_total%[1]s[%[2]s]))`
)

func (c *Console) lireParPasTW(ctx context.Context, m *mesuresLuesTW, p periodeTW, sel string, debut, fin time.Time) {
	fenetre := strconv.FormatInt(int64(p.Pas/time.Second), 10) + "s"
	lire := func(expr string) []alertes.Courbe {
		cs, _, err := c.lecteur.Plage(ctx, fmt.Sprintf(expr, sel, fenetre), debut, fin, p.Pas)
		if err != nil && m.err == nil {
			m.err = err
		}
		m.incomplet = m.incomplet || lecturePassagere(ctx, err)
		return cs
	}
	d0 := debut.UnixMilli() // le premier point couvre le pas d'avant la période
	// total : somme des pas de chaque série ; parT : somme par (étiquette, instant).
	total := func(cs []alertes.Courbe) []alertes.Echantillon {
		out := make([]alertes.Echantillon, 0, len(cs))
		for _, cb := range cs {
			out = append(out, alertes.Echantillon{Etiquettes: cb.Etiquettes, Valeur: sommeApresTW(cb, d0)})
		}
		return out
	}
	parT := func(cs []alertes.Courbe, nom string, facteur float64) []alertes.Courbe {
		idx := map[string]int{}
		var out []alertes.Courbe
		for _, cb := range cs {
			cle := cb.Etiquettes.Get(nom)
			i, ok := idx[cle]
			if !ok {
				i = len(out)
				idx[cle] = i
				out = append(out, alertes.Courbe{Etiquettes: labels.FromStrings(nom, cle)})
			}
			pos := map[int64]int{}
			for j, t := range out[i].T {
				pos[t] = j
			}
			for j, t := range cb.T {
				if j >= len(cb.V) || math.IsNaN(cb.V[j]) {
					continue
				}
				if k, ok := pos[t]; ok {
					out[i].V[k] += cb.V[j] * facteur
				} else {
					pos[t] = len(out[i].T)
					out[i].T = append(out[i].T, t)
					out[i].V = append(out[i].V, cb.V[j]*facteur)
				}
			}
		}
		return out
	}
	req := lire(exprTWReqParPas)
	if m.err != nil {
		return
	}
	m.sites = total(req)
	m.req = parT(req, "classe", 1/p.Pas.Minutes()) // requêtes par minute
	seaux := lire(exprTWSeauxParPas)
	m.err = nil // sans durées (ou trop de séries) : la page reste, sans p95
	m.seaux = total(seaux)
	m.seauxCourbe = parT(seaux, "le", 1)
	m.octets = total(lire(exprTWOctetsParPas))
	m.err = nil
}

// quantileSeaux : quantile q d'un histogramme (seaux cumulés : borne « le »
// → nombre), avec interpolation linéaire dans le seau, comme
// histogram_quantile de Prometheus. NaN : aucune requête mesurée.
func quantileSeaux(q float64, seaux map[float64]float64) float64 {
	if len(seaux) < 2 {
		return math.NaN()
	}
	bornes := make([]float64, 0, len(seaux))
	for le := range seaux {
		bornes = append(bornes, le)
	}
	slices.Sort(bornes)
	if !math.IsInf(bornes[len(bornes)-1], 1) {
		return math.NaN()
	}
	total := seaux[math.Inf(1)]
	if total <= 0 {
		return math.NaN()
	}
	rang := q * total
	precedent, avant := 0.0, 0.0
	for _, le := range bornes {
		n := max(seaux[le], avant) // compteurs lus à des instants voisins : jamais décroissants
		if n >= rang {
			if math.IsInf(le, 1) {
				return precedent // au-delà du dernier seau : sa borne
			}
			if n == avant {
				return le
			}
			return precedent + (le-precedent)*(rang-avant)/(n-avant)
		}
		precedent, avant = le, n
	}
	return precedent
}

// latenceTW : médiane et p95 à chaque point, d'après les seaux.
func latenceTW(cs []alertes.Courbe) []alertes.Courbe {
	if len(cs) == 0 {
		return nil
	}
	parT := map[int64]map[float64]float64{}
	for _, cb := range cs {
		le, err := strconv.ParseFloat(cb.Etiquettes.Get("le"), 64)
		if err != nil {
			continue
		}
		for i, t := range cb.T {
			if i < len(cb.V) && !math.IsNaN(cb.V[i]) {
				if parT[t] == nil {
					parT[t] = map[float64]float64{}
				}
				parT[t][le] += cb.V[i]
			}
		}
	}
	ts := make([]int64, 0, len(parT))
	for t := range parT {
		ts = append(ts, t)
	}
	slices.Sort(ts)
	out := []alertes.Courbe{{Etiquettes: labels.FromStrings("q", "0.5")}, {Etiquettes: labels.FromStrings("q", "0.95")}}
	for _, t := range ts {
		for i, q := range []float64{0.5, 0.95} {
			if v := quantileSeaux(q, parT[t]); !math.IsNaN(v) {
				out[i].T = append(out[i].T, t)
				out[i].V = append(out[i].V, v)
			}
		}
	}
	return out
}

// selecteurTW : filtres de la page en sélecteur PromQL (valeurs échappées).
func selecteurTW(machine, serveur, site string) string {
	var p []string
	for _, x := range [][2]string{{"instance", machine}, {"serveur", serveur}, {"site", site}} {
		if x[1] != "" {
			p = append(p, x[0]+`="`+echapperPromQL(x[1])+`"`)
		}
	}
	return "{" + strings.Join(p, ",") + "}"
}

// siteTW : totaux d'un site sur la période.
type siteTW struct {
	ligneSiteTW
	parClasse map[string]float64
	env, rec  float64
	p95       float64
}

// rangerSitesTW : une ligne par (machine, site, serveur), la plus chargée
// en premier.
func rangerSitesTW(sites, octets, seaux []alertes.Echantillon) []siteTW {
	cle := func(e alertes.Echantillon) string {
		return e.Etiquettes.Get("instance") + "\x00" + e.Etiquettes.Get("site") + "\x00" + e.Etiquettes.Get("serveur")
	}
	par := map[string]*siteTW{}
	for _, e := range sites {
		k := cle(e)
		s := par[k]
		if s == nil {
			s = &siteTW{ligneSiteTW: ligneSiteTW{Site: e.Etiquettes.Get("site"), Serveur: e.Etiquettes.Get("serveur"),
				Machine: e.Etiquettes.Get("instance")}, parClasse: map[string]float64{}, p95: math.NaN()}
			par[k] = s
		}
		if math.IsNaN(e.Valeur) || math.IsInf(e.Valeur, 0) {
			continue
		}
		cl := e.Etiquettes.Get("classe")
		s.parClasse[cl] += e.Valeur
		s.total += e.Valeur
		if cl == "tcp" {
			s.TCP = true
		}
	}
	for _, e := range octets {
		if s := par[cle(e)]; s != nil && !math.IsNaN(e.Valeur) {
			if e.Etiquettes.Get("sens") == "envoye" {
				s.env += e.Valeur
			} else {
				s.rec += e.Valeur
			}
		}
	}
	parSeaux := map[string]map[float64]float64{}
	for _, e := range seaux {
		le, err := strconv.ParseFloat(e.Etiquettes.Get("le"), 64)
		if err != nil || math.IsNaN(e.Valeur) {
			continue
		}
		k := cle(e)
		if parSeaux[k] == nil {
			parSeaux[k] = map[float64]float64{}
		}
		parSeaux[k][le] += e.Valeur
	}
	for k, sx := range parSeaux {
		if s := par[k]; s != nil {
			s.p95 = quantileSeaux(0.95, sx)
		}
	}
	out := make([]siteTW, 0, len(par))
	for _, s := range par {
		if s.total >= 0.5 { // un site sans requête sur la période n'est pas montré
			out = append(out, *s)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].total != out[j].total {
			return out[i].total > out[j].total
		}
		return out[i].Site < out[j].Site
	})
	return out
}

// --- Courbes (dessinées par le serveur : nombres et classes fixes) ---------------------

// grilleTW : instants des points (millisecondes), de debut à fin, comme
// les renvoie le lecteur (debut + k × pas).
func grilleTW(debut, fin time.Time, pas time.Duration) []int64 {
	var g []int64
	for t := debut; !t.After(fin); t = t.Add(pas) {
		g = append(g, t.UnixMilli())
	}
	return g
}

// pileTW : une famille de codes, valeur à chaque point de la grille.
type pileTW struct {
	Classe string
	V      []float64
}

// ordreClassesTW : de bas en haut dans la courbe empilée.
var ordreClassesTW = []string{"2xx", "3xx", "4xx", "5xx", "autre"}

// empilerTW : courbes par classe ramenées sur la grille (tcp compté avec
// « autre » : des connexions, pas des requêtes HTTP).
func empilerTW(cs []alertes.Courbe, grille []int64) []pileTW {
	pos := make(map[int64]int, len(grille))
	for i, t := range grille {
		pos[t] = i
	}
	par := map[string][]float64{}
	for _, cb := range cs {
		cl := cb.Etiquettes.Get("classe")
		if !slices.Contains(ordreClassesTW, cl) {
			cl = "autre"
		}
		v := par[cl]
		if v == nil {
			v = make([]float64, len(grille))
			par[cl] = v
		}
		for i, t := range cb.T {
			if j, ok := pos[t]; ok && i < len(cb.V) && !math.IsNaN(cb.V[i]) && !math.IsInf(cb.V[i], 0) {
				v[j] += cb.V[i]
			}
		}
	}
	var out []pileTW
	for _, cl := range ordreClassesTW {
		if v, ok := par[cl]; ok {
			out = append(out, pileTW{cl, v})
		}
	}
	return out
}

// pointeTW : plus haut total (requêtes par minute) et son instant.
func pointeTW(grille []int64, piles []pileTW) (float64, int64) {
	var mx float64
	var quand int64
	for i, t := range grille {
		s := 0.0
		for _, p := range piles {
			s += p.V[i]
		}
		if s > mx {
			mx, quand = s, t
		}
	}
	return mx, quand
}

const (
	largeurTW = 1000.0
	hauteurTW = 200.0
	margeTW   = 4.0
)

// axeTW : 5 repères du temps, régulièrement espacés (texte sous la
// courbe, hors du dessin : lisible aussi sur téléphone).
func axeTW(grille []int64) []string {
	if len(grille) < 2 {
		return nil
	}
	d0, d1 := grille[0], grille[len(grille)-1]
	format := "15:04"
	if time.Duration(d1-d0)*time.Millisecond > 3*24*time.Hour {
		format = "02/01 15h"
	}
	loc := fuseau.Load()
	out := make([]string, 5)
	for i := range out {
		out[i] = time.UnixMilli(d0 + (d1-d0)*int64(i)/4).In(loc).Format(format)
	}
	return out
}

// svgEmpileTW : requêtes par minute, familles de codes empilées.
func svgEmpileTW(q *req, grille []int64, piles []pileTW) template.HTML {
	if len(grille) < 2 || len(piles) == 0 {
		return ""
	}
	haut := 0.0
	cumul := make([]float64, len(grille))
	for _, p := range piles {
		for i, v := range p.V {
			cumul[i] += v
			haut = max(haut, cumul[i])
		}
	}
	if haut <= 0 {
		haut = 1
	}
	haut *= 1.08
	x := func(i int) float64 { return float64(i) / float64(len(grille)-1) * largeurTW }
	y := func(v float64) float64 { return margeTW + (hauteurTW-margeTW)*(1-v/haut) }
	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="tw-courbe" viewBox="0 0 %.0f %.0f" preserveAspectRatio="none" role="img" aria-label="%s">`,
		largeurTW, hauteurTW, template.HTMLEscapeString(q.T("Requêtes par minute, par famille de codes")))
	bas := make([]float64, len(grille))
	for _, p := range piles {
		var pts []string
		for i := range grille {
			pts = append(pts, fmt.Sprintf("%.1f,%.1f", x(i), y(bas[i]+p.V[i])))
		}
		for i := len(grille) - 1; i >= 0; i-- {
			pts = append(pts, fmt.Sprintf("%.1f,%.1f", x(i), y(bas[i])))
		}
		fmt.Fprintf(&b, `<polygon class="tw-c%s" points="%s"/>`, p.Classe[:1], strings.Join(pts, " "))
		for i := range bas {
			bas[i] += p.V[i]
		}
	}
	b.WriteString(survolTW(grille, hauteurTW, func(i int) string {
		s := nombreCourt(cumul[i]) + " " + q.T("req/min")
		for _, p := range piles {
			if (p.Classe == "4xx" || p.Classe == "5xx") && p.V[i] >= 0.05 {
				s += " · " + p.Classe + q.T(" : ") + nombreCourt(p.V[i])
			}
		}
		return s
	}))
	b.WriteString(`</svg>`)
	courbeAvecAxeTW(&b, nombreCourt(haut/1.08)+" "+q.T("req/min"), grille)
	return template.HTML(b.String()) // #nosec G203 -- nombres et classes fixes ; texte échappé
}

// svgLatenceTW : médiane et p95 du temps de réponse.
func svgLatenceTW(q *req, grille []int64, cs []alertes.Courbe) template.HTML {
	if len(grille) < 2 || len(cs) == 0 {
		return ""
	}
	d0, d1 := grille[0], grille[len(grille)-1]
	haut := 0.0
	for _, cb := range cs {
		for _, v := range cb.V {
			if !math.IsNaN(v) && !math.IsInf(v, 0) {
				haut = max(haut, v)
			}
		}
	}
	if haut <= 0 {
		return ""
	}
	haut *= 1.1
	const h = 120.0
	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="tw-courbe tw-latence" viewBox="0 0 %.0f %.0f" preserveAspectRatio="none" role="img" aria-label="%s">`,
		largeurTW, h, template.HTMLEscapeString(q.T("Temps de réponse : médiane et p95")))
	for _, cb := range cs {
		var pts []string
		for i, t := range cb.T {
			if i < len(cb.V) && !math.IsNaN(cb.V[i]) && !math.IsInf(cb.V[i], 0) && t >= d0 && t <= d1 {
				pts = append(pts, fmt.Sprintf("%.1f,%.1f", float64(t-d0)/float64(d1-d0)*largeurTW, margeTW+(h-margeTW)*(1-cb.V[i]/haut)))
			}
		}
		if len(pts) < 2 {
			continue
		}
		classe := "tw-p50"
		if cb.Etiquettes.Get("q") == "0.95" {
			classe = "tw-p95"
		}
		fmt.Fprintf(&b, `<polyline class="%s" points="%s"/>`, classe, strings.Join(pts, " "))
	}
	valeur := func(quantile string, t int64) string {
		for _, cb := range cs {
			if cb.Etiquettes.Get("q") != quantile {
				continue
			}
			if i, ok := slices.BinarySearch(cb.T, t); ok && i < len(cb.V) && !math.IsNaN(cb.V[i]) {
				a, u := msTW(cb.V[i])
				return a + " " + u
			}
		}
		return ""
	}
	b.WriteString(survolTW(grille, h, func(i int) string {
		m, h95 := valeur("0.5", grille[i]), valeur("0.95", grille[i])
		if m == "" || h95 == "" {
			return ""
		}
		return q.T("médiane") + " " + m + " · p95 " + h95
	}))
	b.WriteString(`</svg>`)
	a, u := msTW(haut / 1.1)
	courbeAvecAxeTW(&b, a+" "+u, grille)
	return template.HTML(b.String()) // #nosec G203 -- nombres et classes fixes ; texte échappé
}

// courbeAvecAxeTW : échelle (en haut) et repères du temps (en bas), en
// texte autour du dessin ; le dessin, lui, s'étire à la largeur.
func courbeAvecAxeTW(b *strings.Builder, echelle string, grille []int64) {
	dessin := b.String()
	b.Reset()
	b.WriteString(`<div class="tw-graphe"><span class="tw-echelle">` + template.HTMLEscapeString(echelle) + `</span>`)
	b.WriteString(dessin)
	b.WriteString(`<div class="tw-axe">`)
	for _, x := range axeTW(grille) {
		b.WriteString(`<span>` + template.HTMLEscapeString(x) + `</span>`)
	}
	b.WriteString(`</div></div>`)
}

// barreCodesTW : part de chaque famille de codes (petite barre SVG ; pas
// de style en ligne, CSP).
func barreCodesTW(par map[string]float64, total float64) template.HTML {
	if total <= 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(`<svg class="tw-codes" viewBox="0 0 120 10" preserveAspectRatio="none" aria-hidden="true">`)
	x := 0.0
	for _, cl := range ordreClassesTW {
		v := par[cl]
		if v <= 0 {
			continue
		}
		l := v / total * 120
		fmt.Fprintf(&b, `<rect class="tw-c%s" x="%.2f" y="0" width="%.2f" height="10"/>`, cl[:1], x, l)
		x += l
	}
	b.WriteString(`</svg>`)
	return template.HTML(b.String()) // #nosec G203 -- nombres et classes fixes
}

// --- Mise en forme ---------------------------------------------------------------------

func nombreUniteTW(v float64) (string, string) {
	switch {
	case v >= 1e6:
		return strings.Replace(strconv.FormatFloat(v/1e6, 'f', 1, 64), ".", ",", 1), "M"
	case v >= 1e4:
		return strconv.FormatFloat(v/1e3, 'f', 0, 64), "k"
	}
	return strconv.FormatFloat(math.Round(v), 'f', 0, 64), ""
}

func pourcentTW(f float64) string {
	p := f * 100
	if p > 0 && p < 0.1 {
		return "< 0,1"
	}
	return strings.Replace(strconv.FormatFloat(p, 'f', 1, 64), ".", ",", 1)
}

// msTW : durée en secondes, montrée en ms (ou en s au-delà de 10 s).
func msTW(s float64) (string, string) {
	if s >= 10 {
		return strconv.FormatFloat(s, 'f', 0, 64), "s"
	}
	ms := s * 1000
	if ms < 10 {
		return strings.Replace(strconv.FormatFloat(ms, 'f', 1, 64), ".", ",", 1), "ms"
	}
	return strconv.FormatFloat(ms, 'f', 0, 64), "ms"
}

func octetsUniteTW(o float64) (string, string) {
	t := tailleLisible(int64(o))
	if i := strings.LastIndexByte(t, ' '); i > 0 {
		return t[:i], t[i+1:]
	}
	return t, ""
}

// nomServeurTW : nom lisible du logiciel.
func nomServeurTW(s string) string {
	switch s {
	case "nginx":
		return "nginx"
	case "traefik":
		return "Traefik"
	case "caddy":
		return "Caddy"
	case "apache":
		return "Apache"
	case "haproxy":
		return "HAProxy"
	case "npm":
		return "Nginx Proxy Manager"
	}
	return s
}

// exprServeursWeb : machines où tourne un serveur web connu (service
// systemd lancé au démarrage, surveillé ou seulement détecté, ou conteneur),
// d'après les métriques déjà reçues.
const exprServeursWeb = `count(count by (instance) (node_systemd_unit_enabled_active{name=~"(nginx|apache2|httpd|caddy|traefik|haproxy)\\.service"} == 1)` +
	` or count by (instance) (mirador_agent_detecte{genre="service", nom=~"(nginx|apache2|httpd|caddy|traefik|haproxy)\\.service"})` +
	` or count by (instance) (node_docker_container_info{image=~".*(nginx|traefik|caddy|httpd|haproxy|openresty|swag).*"}))`

// serveursWebVus : nombre de machines avec un serveur web (aide de la page
// Applications quand le module est décoché). Une requête, cache de 20 s.
func (c *Console) serveursWebVus(ctx context.Context, t time.Time) int {
	es, err := c.instant(ctx, exprServeursWeb, t)
	if err != nil || len(es) == 0 {
		return 0
	}
	return int(es[0].Valeur)
}

// --- Sources ---------------------------------------------------------------------------

// sourcesTW : sources vues par les agents (dernières 5 min), sources
// décochées (réglages) et machines exclues ; listes des filtres.
func (c *Console) sourcesTW(ctx context.Context, q *req, d *donneesTW) {
	ms, _ := c.machines(ctx)
	ids := make(map[string]flotte.InfoMachine, len(ms))
	for _, m := range ms {
		ids[m.Nom] = m
	}
	reg, _ := traficweb.Lire(ctx, c.db)
	d.SansDetail, d.Adresses = reg.SansDetail, reg.Adresses
	d.ExempleFormat = `$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent …`
	d.ChoixAdresses = choixAdressesTW(q)
	par := map[string]*machineTW{}
	machine := func(nom string) *machineTW {
		if m := par[nom]; m != nil {
			return m
		}
		info := ids[nom]
		m := &machineTW{ID: info.ID, Nom: nom, Lien: "/machines/" + url.PathEscape(nom), Exclue: info.ID > 0 && reg.Exclue(info.ID),
			AgentAncien: info.ID > 0 && info.Type != "collecteur" && !flotte.ACapacite(info.Capacites, protocole.CapaciteTraficWeb)}
		par[nom] = m
		return m
	}
	serveurs := map[string]bool{}
	es, _ := c.instant(ctx, exprTWSources, q.t)
	lignes, _ := c.instant(ctx, exprTWLignes, q.t)
	compte := map[string]float64{}
	for _, e := range lignes {
		compte[e.Etiquettes.Get("instance")+"\x00"+e.Etiquettes.Get("source")+"\x00"+e.Etiquettes.Get("resultat")] = e.Valeur
	}
	for _, e := range es {
		nom := e.Etiquettes.Get("instance")
		if _, connue := ids[nom]; !connue {
			continue
		}
		m := machine(nom)
		s := sourceTW{Source: e.Etiquettes.Get("source"), Serveur: nomServeurTW(e.Etiquettes.Get("serveur")),
			CleServeur: e.Etiquettes.Get("serveur"), Format: e.Etiquettes.Get("format"), Etat: e.Etiquettes.Get("etat"), Suivi: true,
			Duree: e.Etiquettes.Get("duree") == "1", Hote: e.Etiquettes.Get("hote") == "1"}
		if s.Serveur != "" {
			serveurs[e.Etiquettes.Get("serveur")] = true
		}
		k := nom + "\x00" + s.Source + "\x00"
		s.Lignes = nombreCourt(compte[k+"reconnues"])
		if n := compte[k+"illisibles"]; n >= 1 {
			s.Illisibles = nombreCourt(n)
		}
		m.Sources = append(m.Sources, s)
	}
	for _, m := range ms {
		for _, src := range reg.Ignorees(m.ID) {
			mt := machine(m.Nom)
			if !slices.ContainsFunc(mt.Sources, func(s sourceTW) bool { return s.Source == src }) {
				mt.Sources = append(mt.Sources, sourceTW{Source: src, Etat: "ignoree"})
			}
		}
		if reg.Exclue(m.ID) {
			machine(m.Nom)
		}
	}
	nums := make(map[string]int64, len(ms))
	for _, m := range ms {
		if m.Type != "collecteur" {
			nums[m.Nom] = m.ID
		}
	}
	c.completerSourcesTW(ctx, q, reg, par, machine, nums)
	for _, m := range par {
		for i := range m.Sources {
			s := &m.Sources[i]
			if slices.Contains(reg.Ignorees(m.ID), s.Source) {
				s.Etat, s.Suivi = "ignoree", false
			}
			s.Libelle = libelleSourceTW(q, s.Source)
			s.Texte = texteEtatTW(q, s.Etat)
			s.TexteCourt = texteCourtEtatTW(q, s.Etat)
		}
		sort.Slice(m.Sources, func(i, j int) bool { return m.Sources[i].Source < m.Sources[j].Source })
		d.Sources = append(d.Sources, *m)
		d.Machines = append(d.Machines, m.Nom)
	}
	sort.Slice(d.Sources, func(i, j int) bool { return d.Sources[i].Nom < d.Sources[j].Nom })
	slices.Sort(d.Machines)
	d.Resume = resumerSourcesTW(d.Sources, d.Machine)
	d.Onglet.ACorriger = d.Resume.ACorriger
	for s := range serveurs {
		d.Serveurs = append(d.Serveurs, s)
	}
	slices.Sort(d.Serveurs)
}

// libelleSourceTW : « fichier:/var/log/nginx/access.log » → texte lisible.
func libelleSourceTW(q *req, s string) string {
	genre, nom, _ := strings.Cut(s, ":")
	switch genre {
	case "fichier":
		return nom
	case "docker":
		return q.Tf("conteneur %s (sortie)", nom)
	case "journal":
		return q.Tf("journal du système (%s)", nom)
	}
	return s
}

func texteEtatTW(q *req, etat string) string {
	switch etat {
	case "lu":
		return q.T("lu")
	case "attente":
		return q.T("en attente de lignes")
	case "illisible":
		return q.T("format non reconnu : plus de 10 % de lignes illisibles")
	case "droits":
		return q.T("pas le droit de lire : relancer le script d'installation de l'agent avec --trafic-web")
	case "ignoree":
		return q.T("non suivie")
	case "format":
		return q.T("format personnalisé refusé par l'agent")
	}
	return etat
}

// texteCourtEtatTW : état à corriger en quelques mots (le détail est
// dans la carte « À corriger »).
func texteCourtEtatTW(q *req, etat string) string {
	switch etat {
	case "illisible":
		return q.T("format non reconnu")
	case "droits":
		return q.T("pas le droit de lire")
	case "format":
		return q.T("format personnalisé refusé")
	}
	return texteEtatTW(q, etat)
}

// --- Actions (administrateur) ----------------------------------------------------------

// retourTW : retour vers la page d'où vient le formulaire, en gardant ses
// filtres (adresse locale : pages du trafic web ou leurs réglages).
func retourTW(q *req) string {
	r := q.r.PostFormValue("retour")
	if !(strings.HasPrefix(r, "/web-traffic") || strings.HasPrefix(r, "/settings/web-traffic")) || strings.ContainsAny(r, "\\\r\n") {
		return "/web-traffic/sources"
	}
	return r
}

// ecrireReglagesTW : enregistre (audit), puis les agents relisent leur
// configuration.
func (c *Console) ecrireReglagesTW(q *req, modifier func(*traficweb.Reglages) error) error {
	ctx := q.r.Context()
	r, err := traficweb.Lire(ctx, c.db)
	if err != nil {
		return err
	}
	avant := r.JSON()
	if err := modifier(&r); err != nil {
		return err
	}
	if err := r.Valider(); err != nil {
		return err
	}
	apres := r.JSON()
	if apres == avant {
		return nil
	}
	// Change ce que lisent les agents : code 2FA (SPEC § 315).
	if err := c.verifierCode(q); err != nil {
		return err
	}
	if err := c.dansTx(ctx, func(tx *sql.Tx) error {
		return errors.Join(ecrireReglage(ctx, tx, traficweb.Cle, apres, q.qui(), q.t),
			Auditer(ctx, tx, q.qui(), "reglages_trafic_web", traficweb.Cle, avant, apres, q.ip.String(), q.t))
	}); err != nil {
		return err
	}
	flotte.SignalerConfig()
	return nil
}

// machineTWDuFormulaire : machine connue d'après son identifiant.
func (c *Console) machineTWDuFormulaire(q *req) (flotte.InfoMachine, error) {
	id, _ := strconv.ParseInt(q.r.PostFormValue("machine"), 10, 64)
	ms, err := c.machines(q.r.Context())
	if err != nil {
		return flotte.InfoMachine{}, err
	}
	for _, m := range ms {
		if m.ID == id && id > 0 {
			return m, nil
		}
	}
	return flotte.InfoMachine{}, errors.New("machine inconnue")
}

// postSourceTW : case « Suivi » d'une source.
func (c *Console) postSourceTW(q *req) {
	m, err := c.machineTWDuFormulaire(q)
	src := q.r.PostFormValue("source")
	if err == nil {
		err = config.ValiderSourceWeb(src)
	}
	suivi := q.r.PostFormValue("suivi") == "1"
	if err == nil {
		err = c.ecrireReglagesTW(q, func(r *traficweb.Reglages) error {
			cle := strconv.FormatInt(m.ID, 10)
			l := slices.DeleteFunc(slices.Clone(r.SourcesIgnorees[cle]), func(s string) bool { return s == src })
			if !suivi {
				l = append(l, src)
			}
			r.SourcesIgnorees[cle] = l
			return nil
		})
	}
	ok := q.Tf("%s : source de nouveau lue", m.Nom)
	if !suivi {
		ok = q.Tf("%s : source plus lue (l'agent arrête en quelques secondes)", m.Nom)
	}
	c.retour(q, retourTW(q), err, ok)
}

// postMachineTW : exclure une machine (son agent ne lit plus rien) ou la
// reprendre.
func (c *Console) postMachineTW(q *req) {
	m, err := c.machineTWDuFormulaire(q)
	exclure := q.r.PostFormValue("exclure") == "1"
	if err == nil {
		err = c.ecrireReglagesTW(q, func(r *traficweb.Reglages) error {
			r.MachinesExclues = slices.DeleteFunc(r.MachinesExclues, func(id int64) bool { return id == m.ID })
			if exclure {
				r.MachinesExclues = append(r.MachinesExclues, m.ID)
			}
			return nil
		})
	}
	ok := q.Tf("%s : journaux d'accès de nouveau lus", m.Nom)
	if exclure {
		ok = q.Tf("%s : plus aucun journal d'accès lu sur cette machine", m.Nom)
	}
	vers := retourTW(q)
	if strings.HasPrefix(q.r.PostFormValue("retour"), "/machines/") {
		vers = "/machines/" + url.PathEscape(m.Nom)
	}
	c.retour(q, vers, err, ok)
}

// postEffacerTW : « Effacer les données du trafic web » (confirmation).
func (c *Console) postEffacerTW(q *req) {
	var err error
	switch {
	case q.r.PostFormValue("confirmer") != "1":
		err = errors.New(q.T("cocher la case de confirmation pour effacer"))
	default:
		if err = c.verifierCode(q); err != nil { // SPEC § 315
			break
		}
		// Classements horaires d'abord (SPEC § 219, lot 3) : dans la base
		// de l'interface, toujours là.
		err = traficweb.EffacerHeures(q.r.Context(), c.db)
		if err == nil && c.opt.Metriques == nil {
			err = errors.New(q.T("métriques indisponibles"))
		}
		if err == nil {
			err = c.opt.Metriques.Effacer(q.r.Context(), labels.MustNewMatcher(labels.MatchRegexp, string(model.MetricNameLabel), "mirador_web_.*"))
		}
		if err == nil {
			err = Auditer(q.r.Context(), c.db, q.qui(), "effacer_trafic_web", "mirador_web_*", "", "", q.ip.String(), q.t)
		}
	}
	c.retour(q, "/settings/web-traffic", err, q.T("données du trafic web effacées"))
}
