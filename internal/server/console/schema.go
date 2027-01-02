// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/ipam"
)

// Schéma réseau (demande du 12/12, maquettes validées, SPEC § 214) :
//   - /network-map?vue=logique : Internet → site → sous-réseaux de l'IPAM et
//     leurs adresses ;
//   - /network-map?vue=physique : câbles et ports (SPEC § 214.6) ;
//   - /network-map?vue=debits : même arbre, débits en direct (SPEC § 214.7) ;
//   - /network-map?vue=hebergement : hôtes → VM et LXC → conteneurs.
// Paramètres : site (un site à la fois, vide = tous), sel (élément choisi,
// détail dans le volet de droite), deplier (hôte dont toutes les VM sont
// montrées). Tout est calculé à chaque page, sans JavaScript, à partir de
// données déjà là (IPAM, métriques Proxmox et Docker, alertes en cours) :
// rien en base, aucune tâche de fond.
//
// Refusée aux comptes limités à un site (page non déclarée « limite », comme
// l'IPAM) : c'est une carte de tout le réseau.

func (c *Console) routesSchema() {
	c.mux.HandleFunc("GET /network-map", c.lecture(c.pageSchema))
	c.mux.HandleFunc("GET /network-map/export", c.lecture(c.exportSchemaPage))
}

// schemaActif : module « schema » coché (Réglages › Fonctions).
// Liste gardée en mémoire : aucune requête de plus.
func (c *Console) schemaActif() bool { return !c.modulesCaches()["schema"] }

// SchemaActif : pour la flotte (relevé de la topologie par les
// collecteurs, SPEC § 214.6).
func (c *Console) SchemaActif() bool { return c.schemaActif() }

// Limites du dessin : au-delà, « + N autres ».
const (
	maxAdressesCadre = 8  // adresses par sous-réseau
	maxCadres        = 40 // sous-réseaux dessinés
	maxInvites       = 10 // VM et LXC par hôte (sauf « déplier »)
	maxConteneurs    = 8  // conteneurs par VM ou par hôte
	maxSeules        = 15 // machines « sans VM ni conteneur »
	maxHotes         = 40 // hôtes dessinés
)

// etatSchema : paramètres de la page (déjà vérifiés).
type etatSchema struct {
	vue, site, sel, deplier string
	arret                   bool   // onglet Débits : direct arrêté (direct=0)
	export                  string // "", « dessin » ou « graphe » (voir calculerSchema)
}

// lien : adresse de la page avec ces paramètres (vides omis).
func (e etatSchema) lien(sel, deplier string) string {
	v := url.Values{}
	v.Set("vue", e.vue)
	if e.site != "" {
		v.Set("site", e.site)
	}
	if sel != "" {
		v.Set("sel", sel)
	}
	if deplier != "" {
		v.Set("deplier", deplier)
	}
	if e.arret {
		v.Set("direct", "0")
	}
	return "/network-map?" + v.Encode()
}

// choixSchema : un onglet.
type choixSchema struct {
	Nom, Lien string
	Actif     bool
}

// chiffreSchema : une case du haut de la page.
type chiffreSchema struct {
	Titre, Valeur, Bas, Classe, Lien string
}

// ligneVolet : une ligne « nom : valeur » du volet.
type ligneVolet struct {
	Nom, Valeur      string
	Pastille, Classe string // pastille après la valeur
	Mono             bool   // valeur en police à chasse fixe (adresse)
	Lien             string
}

// elementVolet : une ligne de la liste du volet.
type elementVolet struct {
	A, B             string
	B2               string // 2e ligne de B, sans retour à la ligne (débits)
	Pastille, Classe string
	Lien             string
}

// voletSchema : détail de l'élément choisi.
type voletSchema struct {
	Titre, Sous string
	Lignes      []ligneVolet
	ListeTitre  string
	Liste       []elementVolet
	Plus        string
	Boutons     []choixSchema
	// Courbe : débits de la dernière heure (onglet Débits).
	Courbe        template.HTML
	CourbeLegende string
	// Facade : ports d'un switch relevé en SNMP (SPEC § 254.6), nil sinon.
	Facade *facadeDessin
}

type donneesSchema struct {
	Vue      string
	Onglets  []choixSchema
	Sites    []string
	Site     string
	Chiffres []chiffreSchema
	Dessin   *dessinSchema
	Volet    *voletSchema
	// Message : à la place du dessin (IPAM désactivé, rien à montrer).
	Message, MessageLien, MessageTexteLien string
	// Reste : éléments non dessinés faute de place (« choisir un site »).
	Reste string
	// Avis : collecteurs sans nouvelles (SPEC § 255.5), au-dessus du dessin.
	Avis []string
	// Desactive : module décoché dans Réglages › Fonctions.
	Desactive bool
	// Onglet Débits : page rechargée en fond (Direct), liens pour
	// arrêter et reprendre, rythme et durée maximale (secondes).
	Direct                bool
	LienArret, LienDirect string
	DirectSec, DirectMax  int
	// Barre d'outils (lot 4, SPEC § 214.9) : nom de la vue et du site
	// montrés, exports proposés, lien du volet sans élément choisi.
	NomVue, NomSite string
	Exports         []exportSchema
	LienFermer      string
	// graphe : export complet (rien de replié), seulement pour l'export.
	graphe *grapheSchema
}

// --- États des alertes ------------------------------------------------------------------

// etatsAlertes : pire gravité des alertes actives (2 critique, 1
// avertissement) par machine, par invité Proxmox (« hôte\x00id ») et par
// conteneur (« machine\x00nom »).
type etatsAlertes struct {
	machines, invites, conteneurs map[string]int
	nb                            map[string]int // alertes actives par machine
	// liensLents : « équipement\x00port » des ports en alerte « lien plus
	// lent que prévu » (vue physique, SPEC § 214.6).
	liensLents map[string]bool
	// muettes : machines approuvées sans nouvelles depuis delaiMuette
	// (SPEC § 254.3) : boîte et câble en rouge pointillé.
	muettes map[string]bool
	// grises : équipements relevés par un collecteur lui-même muet (SPEC
	// § 255.5) : leur état est inconnu, pas en panne ; en gris.
	// collecteursMuets : collecteur → nombre de ses équipements en gris.
	grises           map[string]bool
	collecteursMuets map[string]int
	// charge : dernière mesure CPU et mémoire de chaque machine, en %
	// (SPEC § 254.5 ; -1 : inconnue). Lue seulement pour les vues qui la
	// montrent.
	charge map[string]chargeMachine
	// ipMachine : adresse de chaque machine du parc (IPAM, la plus
	// récente ; SPEC § 254.5).
	ipMachine map[string]string
	// palette : couleur de chaque VLAN (SPEC § 254.1), la même dans toutes
	// les vues.
	palette *paletteVLAN
	// choisi : élément choisi (« p:m:nas ») : son câble est mis en valeur
	// (SPEC § 255.8).
	choisi string
}

func (c *Console) etatsAlertes() etatsAlertes {
	e := etatsAlertes{machines: map[string]int{}, invites: map[string]int{}, conteneurs: map[string]int{}, nb: map[string]int{}, liensLents: map[string]bool{}}
	if c.opt.Alertes == nil {
		return e
	}
	liste := c.opt.Alertes.EnCours()
	if len(liste) == 0 {
		return e
	}
	return etatsDe(sansPrises(liste, c.prisesEnCharge(context.Background())))
}

// sansPrises : alertes qui colorent encore leur machine (voir sansCouleur).
func sansPrises(liste []alertes.Alerte, prises map[int64]infoPrise) []alertes.Alerte {
	out := make([]alertes.Alerte, 0, len(liste))
	for _, a := range liste {
		if _, prise := prises[a.ID]; !prise || !sansCouleur(a.Gravite) {
			out = append(out, a)
		}
	}
	return out
}

// etatsDe : états du schéma d'après les alertes en cours (à part pour être
// testé sans moteur d'alertes).
func etatsDe(liste []alertes.Alerte) etatsAlertes {
	e := etatsAlertes{machines: map[string]int{}, invites: map[string]int{}, conteneurs: map[string]int{}, nb: map[string]int{}, liensLents: map[string]bool{}}
	for _, a := range liste {
		if a.Etat != "active" {
			continue
		}
		g := 0
		switch a.Gravite {
		case alertes.Critique:
			g = 2
		case alertes.Avertissement:
			g = 1
		}
		m := a.Machine()
		e.nb[m]++
		if a.Regle == regleLienLent && a.Etiquettes.Get("ifName") != "" {
			e.liensLents[m+"\x00"+a.Etiquettes.Get("ifName")] = true
		}
		if g == 0 {
			continue
		}
		switch {
		case a.Etiquettes.Get("id") != "" && genreConnu(a.Etiquettes.Get("type")):
			k := m + "\x00" + a.Etiquettes.Get("id")
			e.invites[k] = max(e.invites[k], g)
		case strings.HasPrefix(a.Regle, "Conteneur") && a.Etiquettes.Get("name") != "":
			k := m + "\x00" + a.Etiquettes.Get("name")
			e.conteneurs[k] = max(e.conteneurs[k], g)
		case m != "":
			// Une alerte sans machine (santé de mirador…) ne doit pas
			// colorer les appareils sans machine (switch vu par LLDP…).
			e.machines[m] = max(e.machines[m], g)
		}
	}
	return e
}

// point : classe du point d'état d'une gravité.
func point(g int) string {
	switch g {
	case 2:
		return "err"
	case 1:
		return "att"
	}
	return "ok"
}

// pastilleGravite : pastille d'une gravité (volet).
func (q *req) pastilleGravite(g int) (string, string) {
	switch g {
	case 2:
		return q.T("alerte"), "erreur"
	case 1:
		return q.T("avertissement"), "attention"
	}
	return "OK", "ok"
}

// --- Page ------------------------------------------------------------------------------

func (c *Console) pageSchema(q *req) {
	// Module désactivé : la page n'existe plus (404) et rien n'est lu ni
	// calculé (demande du 12/12 : « il faut que ce module soit désactivable »).
	if !c.schemaActif() {
		c.rendreCode(q, http.StatusNotFound, "schema", "Schéma réseau", "schema", donneesSchema{Desactive: true})
		return
	}
	d, e, ok := c.calculerSchema(q, "")
	if !ok {
		return
	}
	c.outilsSchema(q, e, &d)
	c.rendre(q, "schema", "Schéma réseau", "schema", d)
}

// calculerSchema : données de la vue demandée (paramètres de l'adresse).
// export : "" pour la page ; « dessin » pour l'export SVG (le dessin comme
// à l'écran, sans élément choisi ni volet) ; « graphe » pour les exports
// complets (rien de replié, voir schema_graphe.go). Faux : réponse déjà
// envoyée (erreur).
func (c *Console) calculerSchema(q *req, export string) (donneesSchema, etatSchema, bool) {
	ctx := q.r.Context()
	u := q.r.URL.Query()
	ipamOK := c.ipamActif(ctx)
	e := etatSchema{vue: u.Get("vue"), export: export}
	vueDemandee := e.vue == "logique" || e.vue == "hebergement" || e.vue == "physique" || e.vue == "debits"
	if !vueDemandee {
		e.vue = ""
	}
	ms, err := c.machines(ctx)
	if err != nil {
		c.journal.Error("schéma réseau : machines", "erreur", err)
		http.Error(q.w, q.T("Erreur interne."), http.StatusInternalServerError)
		return donneesSchema{}, e, false
	}
	var donnees *ipam.Donnees
	// Lecture en panne : à ne pas confondre avec « désactivé ». Réglage pas
	// encore en mémoire après ipamActif : il n'a pas pu être lu.
	ipamRate := !ipamOK && c.ipamCourant.Load() == 0
	if ipamOK {
		reg, err := ipam.Lire(ctx, c.db)
		if err == nil && reg.Actif {
			donnees, err = ipam.Charger(ctx, c.db, reg, q.t)
		}
		if ipamRate = err != nil; ipamRate {
			c.journal.Error("schéma réseau : adresses IP", "erreur", err)
		}
	}
	d := donneesSchema{Vue: e.vue, Sites: sitesSchema(ms, donnees)}
	if s := u.Get("site"); slices.Contains(d.Sites, s) {
		e.site = s
	}
	d.Site = e.site
	if s := u.Get("sel"); len(s) <= 300 && export == "" {
		e.sel = s
	}
	if s := u.Get("deplier"); len(s) <= 200 && export != "graphe" {
		e.deplier = s
	}
	// Onglets adaptés au parc (SPEC § 214.8) : seulement ceux qui ont de
	// quoi dessiner pour ce site ; sans vue demandée, le premier d'entre
	// eux. Rien nulle part : tous les onglets, chacun dit quoi faire.
	dispo := c.vuesDisponibles(q, e.site, ms, donnees)
	if ipamRate && len(dispo) > 0 {
		dispo["logique"] = true // l'onglet reste, et dit la panne
	}
	if e.vue == "" {
		e.vue = "hebergement"
		if ipamOK {
			e.vue = "logique"
		}
		for _, v := range ordreVues {
			if dispo[v] {
				e.vue = v
				break
			}
		}
	}
	d.Vue = e.vue
	if e.vue == "debits" {
		e.arret = u.Get("direct") == "0"
		d.Direct, d.DirectSec, d.DirectMax = !e.arret, directDebitsSec, directDebitsMax
		marche, arret := e, e
		marche.arret, arret.arret = false, true
		d.LienDirect, d.LienArret = marche.lien(e.sel, e.deplier), arret.lien(e.sel, e.deplier)
	}
	aucune := len(dispo) == 0
	for _, o := range []struct{ vue, nom string }{{"logique", "Logique (IP, VLAN)"}, {"physique", "Physique (câbles, ports)"}, {"debits", "Débits (direct)"}, {"hebergement", "Hébergement"}} {
		if !aucune && !dispo[o.vue] && o.vue != e.vue {
			continue
		}
		d.Onglets = append(d.Onglets, choixSchema{Nom: q.T(o.nom), Lien: etatSchema{vue: o.vue, site: e.site}.lien("", ""), Actif: o.vue == e.vue})
	}
	etats := c.etatsAlertes()
	etats.noterMuettes(ms, q.t, func() map[string]string {
		r, _ := flotte.RelevesParCollecteur(ctx, c.db)
		return r
	})
	d.Avis = q.avisCollecteurs(etats.collecteursMuets)
	etats.ipMachine = ipsMachines(donnees)
	etats.choisi = e.sel
	if e.vue == "physique" || e.vue == "hebergement" {
		etats.charge = c.lireCharges(ctx, q.t)
	}
	if e.vue != "hebergement" {
		etats.palette = nouvellePalette(donnees, c.vlansPorts(ctx, q.t))
	}
	switch e.vue {
	case "logique":
		if ipamRate {
			d.Message = q.T("Les adresses de l'IPAM n'ont pas pu être lues : recharger la page.")
		} else if donnees == nil {
			d.Message = q.T("La vue logique a besoin de l'IPAM, désactivé pour l'instant.")
			if q.admin() {
				d.MessageLien, d.MessageTexteLien = cheminFonctions+"#ipam", q.T("Activer l'IPAM")
			}
		} else {
			c.vueLogique(q, e, &d, donnees, ms, etats)
		}
	case "physique", "debits":
		c.vuePhysique(q, e, &d, ms, donnees, etats)
	default:
		c.vueHebergement(q, e, &d, ms, donnees, etats)
	}
	return d, e, true
}

// ordreVues : vues proposées d'office, dans cet ordre (pas Débits : le
// direct ne démarre que si on le demande).
var ordreVues = []string{"logique", "physique", "hebergement"}

// vuesDisponibles : vues qui ont de quoi dessiner pour ce site ("" : tous).
// Lectures légères (les mêmes requêtes que les vues, gardées 20 s dans le
// cache des requêtes).
func (c *Console) vuesDisponibles(q *req, site string, ms []flotte.InfoMachine, donnees *ipam.Donnees) map[string]bool {
	ctx := q.r.Context()
	dispo := map[string]bool{}
	if len(reseauxDuSite(donnees, site, ms)) > 0 {
		dispo["logique"] = true
	}
	if c.lecteur != nil {
		if ech, err := c.instant(ctx, `count(last_over_time(mirador_topo_equipement_info[15m])) or count(last_over_time(mirador_unifi_lien_info[15m]))`, q.t); err == nil && len(ech) > 0 {
			dispo["physique"], dispo["debits"] = true, true
		}
	}
	// Hébergement : un hôte d'invités ou de conteneurs dans le site.
	dansSite := map[string]bool{}
	for _, m := range ms {
		if m.Statut == "approuvee" && (site == "" || m.Site == site) {
			dansSite[m.Nom] = true
		}
	}
	for _, inv := range c.lireInvites(ctx, q) {
		if dansSite[inv.hote] {
			dispo["hebergement"] = true
			break
		}
	}
	if !dispo["hebergement"] && c.lecteur != nil {
		for _, l := range c.conteneursDuParc(ctx, q.t) {
			if dansSite[l.Machine] {
				dispo["hebergement"] = true
				break
			}
		}
	}
	return dispo
}

// sitesSchema : sites des machines et des sous-réseaux, triés.
func sitesSchema(ms []flotte.InfoMachine, d *ipam.Donnees) []string {
	vu := map[string]bool{}
	for _, m := range ms {
		if m.Site != "" {
			vu[m.Site] = true
		}
	}
	if d != nil {
		for _, s := range d.Sites() {
			vu[s] = true
		}
	}
	out := make([]string, 0, len(vu))
	for s := range vu {
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}

// --- Vue logique ------------------------------------------------------------------------

// cadreLogique : un sous-réseau (ou les adresses publiques) et ses adresses.
type cadreLogique struct {
	cle      string // « r:préfixe » ; « p: » pour les adresses publiques
	reseau   ipam.Reseau
	publique bool
	site     string         // site du sous-réseau (ou des adresses publiques)
	adresses []ipam.Adresse // une par adresse IP (la plus récente)
}

func (c *Console) vueLogique(q *req, e etatSchema, d *donneesSchema, donnees *ipam.Donnees, ms []flotte.InfoMachine, etats etatsAlertes) {
	var cadres []cadreLogique
	index := map[netip.Prefix]int{}
	ipv6 := map[netip.Prefix]bool{} // pas dessinés, mais leurs problèmes comptent (SPEC § 596)
	for _, r := range reseauxDuSite(donnees, e.site, ms) {
		if !r.Prefixe.Addr().Is4() {
			ipv6[r.Prefixe] = true
			continue
		}
		index[r.Prefixe] = len(cadres)
		cadres = append(cadres, cadreLogique{cle: "r:" + r.Prefixe.String(), reseau: r, site: r.Site})
	}
	// Adresses publiques : un cadre par site (VPS rangés avec leur site :
	// celui de l'adresse, sinon celui de sa machine, comme la vue physique).
	siteMachine := map[string]string{}
	for _, m := range ms {
		siteMachine[m.Nom] = m.Site
	}
	publiques := map[string]*cadreLogique{}
	var sitesPub []string
	vues := map[netip.Addr]bool{}
	nbVues, nbInconnues, nbConflits, conflitsIPv6 := 0, 0, 0, 0
	for _, a := range donnees.Toutes() { // triées par adresse, la plus récente d'abord
		if a.Libre || vues[a.IP] {
			continue
		}
		if r, ok := donnees.ReseauDe(a.IP); ok && ipv6[r.Prefixe] {
			vues[a.IP] = true
			if a.Inconnue() {
				nbInconnues++
			}
			if a.Conflit {
				nbConflits++
				conflitsIPv6++
			}
			continue
		}
		r, ok := donnees.ReseauDe(a.IP)
		if !ok {
			// Hors de tout sous-réseau : seules les publiques ont un cadre.
			st := premierNonVide(a.Site, siteMachine[a.Machine])
			if !ipam.Privee(a.IP) && (e.site == "" || st == e.site) {
				vues[a.IP] = true
				pub := publiques[st]
				if pub == nil {
					pub = &cadreLogique{cle: "p:" + st, publique: true, site: st}
					publiques[st] = pub
					sitesPub = append(sitesPub, st)
				}
				pub.adresses = append(pub.adresses, a)
			}
			continue
		}
		i, ok := index[r.Prefixe]
		if !ok {
			continue // autre site, ou IPv6
		}
		vues[a.IP] = true
		cadres[i].adresses = append(cadres[i].adresses, a)
		nbVues++
		if a.Inconnue() {
			nbInconnues++
		}
		if a.Conflit {
			nbConflits++
		}
	}
	slices.Sort(sitesPub)
	for _, st := range sitesPub {
		cadres = append(cadres, *publiques[st])
	}
	// Chiffres du haut.
	bas := q.T("IPv4 dans l'IPAM")
	if len(ipv6) > 0 {
		bas = accorderTexteL(q.l, q.Tf("+ %d en IPv6 (voir l'IPAM)", len(ipv6)))
	}
	basConflits := q.T("même adresse, plusieurs MAC")
	if conflitsIPv6 > 0 {
		basConflits = q.Tf("dont %d en IPv6 (voir l'IPAM)", conflitsIPv6)
	}
	d.Chiffres = []chiffreSchema{
		{Titre: q.T("Sous-réseaux"), Valeur: strconv.Itoa(len(index)), Bas: bas, Lien: "/ipam"},
		{Titre: q.T("Adresses vues"), Valeur: strconv.Itoa(nbVues), Bas: q.T("dans ces sous-réseaux"), Lien: "/ipam/subnet?p=toutes"},
		{Titre: q.T("Appareils inconnus"), Valeur: strconv.Itoa(nbInconnues), Bas: q.T("ni machine du parc, ni nom"), Lien: "/ipam/subnet?p=toutes&f=inconnues"},
		{Titre: q.T("Conflits"), Valeur: strconv.Itoa(nbConflits), Bas: basConflits, Lien: "/ipam/subnet?p=toutes&f=conflits"},
	}
	if nbInconnues > 0 {
		d.Chiffres[2].Classe = "attention"
	}
	if nbConflits > 0 {
		d.Chiffres[3].Classe = "erreur"
	}
	if len(cadres) == 0 {
		d.Message = q.T("Aucun sous-réseau pour ce choix. Ils apparaissent quand les agents envoient leurs adresses (IPAM).")
		return
	}
	if e.export == "graphe" { // export complet : tous les sous-réseaux
		d.graphe = q.grapheLogique(cadres, etats)
		return
	}
	if len(cadres) > maxCadres {
		d.Reste = accorderTexteL(q.l, q.Tf("%d sous-réseau(x) non dessiné(s) : choisir un site.", len(cadres)-maxCadres))
		cadres = cadres[:maxCadres]
	}
	d.Dessin = c.dessinLogique(q, e, cadres, etats)
	// Panneau « Réseaux » : les VLAN des cadres dessinés (SPEC § 254.1).
	var vlans []int
	for _, cl := range cadres {
		if v := cl.reseau.VLAN; !cl.publique && v > 0 && !slices.Contains(vlans, v) {
			vlans = append(vlans, v)
		}
	}
	slices.Sort(vlans)
	ajouterPanneau(q, d.Dessin, etats.palette, vlans, false)
	if e.export == "" {
		d.Volet = c.voletLogique(q, e, cadres, ms, etats)
	}
}

// gravitePuce : état d'une adresse (machine en alerte, inconnue, conflit).
func classeAdresse(a ipam.Adresse, etats etatsAlertes) (classe string, rang int) {
	switch {
	case a.Machine != "" && etats.gravite(a.Machine) == 2:
		return "panne", 4
	case a.Conflit:
		return "conflit", 3
	case a.Machine != "" && etats.gravite(a.Machine) == 1:
		return "attention", 2
	case a.Machine != "" && etats.grises[a.Machine]: // collecteur muet : état inconnu
		return "releve-muet", 1
	case a.Inconnue():
		return "inconnu", 1
	}
	return "", 0
}

// finAdresse : fin courte d'une adresse dans son sous-réseau (« .11 »).
func finAdresse(ip netip.Addr, p netip.Prefix) string {
	if ip.Is4() && p.IsValid() {
		b := ip.As4()
		switch {
		case p.Bits() >= 24:
			return "." + strconv.Itoa(int(b[3]))
		case p.Bits() >= 16:
			return fmt.Sprintf(".%d.%d", b[2], b[3])
		}
	}
	return ip.String()
}

// nomAdresse : machine du parc, sinon nom trouvé ou saisi, sinon « inconnu ».
func (q *req) nomAdresse(a ipam.Adresse) string {
	switch {
	case a.Machine != "":
		return a.Machine
	case a.Nom != "":
		return a.Nom
	}
	return q.T("inconnu")
}

// titreCadre : « VLAN 10 · Serveurs », « Serveurs », sinon le préfixe.
func (q *req) titreCadre(cl cadreLogique) (titre, sous string) {
	if cl.publique {
		return q.T("Adresses publiques"), q.T("VPS, hébergeurs")
	}
	r := cl.reseau
	titre = r.Nom
	if r.VLAN > 0 {
		if titre != "" {
			titre = fmt.Sprintf("VLAN %d · %s", r.VLAN, titre)
		} else {
			titre = fmt.Sprintf("VLAN %d", r.VLAN)
		}
	}
	if titre == "" { // sans nom : le préfixe en titre, pas répété dessous
		return r.Prefixe.String(), ""
	}
	return titre, r.Prefixe.String()
}

func (c *Console) dessinLogique(q *req, e etatSchema, cadres []cadreLogique, etats etatsAlertes) *dessinSchema {
	const marge, pad = 20.0, 12.0
	d := &dessinSchema{L: schemaLargeur, Aide: q.T("Schéma logique : sites, sous-réseaux et adresses")}
	// Sites des cadres, triés, « sans site » en dernier.
	vu := map[string]bool{}
	for _, cl := range cadres {
		vu[cl.site] = true
	}
	var sites []string
	for st := range vu {
		if st != "" {
			sites = append(sites, st)
		}
	}
	slices.Sort(sites)
	if vu[""] {
		sites = append(sites, "")
	}
	// Un site choisi, ou un seul site : un seul arbre, sans cadre.
	if e.site != "" || len(sites) <= 1 {
		nom := q.T("Tous les sites")
		switch {
		case e.site != "":
			nom = q.Tf("Site %s", e.site)
		case len(sites) == 1 && sites[0] != "":
			nom = q.Tf("Site %s", sites[0])
		}
		d.H = c.arbreLogique(q, e, d, cadres, nom, marge, schemaLargeur-2*marge, 0, etats)
		return d
	}
	// Plusieurs sites : un cadre par site, chacun avec son accès Internet
	// et ses sous-réseaux (SPEC § 214.8).
	y := 10.0
	for _, st := range sites {
		var du []cadreLogique
		for _, cl := range cadres {
			if cl.site == st {
				du = append(du, cl)
			}
		}
		titre, nom := q.Tf("SITE %s", strings.ToUpper(st)), q.Tf("Site %s", st)
		if st == "" {
			titre, nom = q.T("SANS SITE"), q.T("Sans site")
		}
		iz, y0 := len(d.Zones), y
		// VPS sans site : « hors site » ; ceux d'un site gardent son nom,
		// comme dans la vue physique (retour du 13/12).
		if st == "" && seulesPubliques(du) {
			titre = q.T("HORS SITE")
		}
		y = c.arbreLogique(q, e, d, du, nom, marge+pad, schemaLargeur-2*marge-2*pad, y+20, etats)
		d.Zones = slices.Insert(d.Zones, iz, zoneDessin{X: marge, Y: y0, L: schemaLargeur - 2*marge, H: y - y0 + 10, Titre: titre})
		y += 30
	}
	d.H = y
	return d
}

// seulesPubliques : rien que des adresses publiques (pas de sous-réseau).
func seulesPubliques(cs []cadreLogique) bool {
	for _, cl := range cs {
		if !cl.publique {
			return false
		}
	}
	return len(cs) > 0
}

// arbreLogique : Internet → site → sous-réseaux en grille, dans
// [x0, x0+l] à partir de y0 ; renvoie le bas.
func (c *Console) arbreLogique(q *req, e etatSchema, d *dessinSchema, cadres []cadreLogique, nomSite string, x0, l, y0 float64, etats etatsAlertes) float64 {
	const (
		ecart    = 14.0
		parLigne = 4
	)
	lCadre := min(210.0, (l-(parLigne-1)*ecart)/parLigne)
	milieu := x0 + l/2
	// Adresses publiques seules (VPS sans site) : la grille, sans Internet
	// ni nœud de site.
	if seulesPubliques(cadres) {
		xg := x0 + (l-(float64(min(len(cadres), parLigne))*lCadre+float64(min(len(cadres), parLigne)-1)*ecart))/2
		y, hLigne := y0+14, 0.0
		for i, cl := range cadres {
			if i > 0 && i%parLigne == 0 {
				y, hLigne = y+hLigne+20, 0
			}
			hLigne = max(hLigne, c.cadreLogique(q, e, d, cl, xg+float64(i%parLigne)*(lCadre+ecart), y, lCadre, etats))
		}
		return y + hLigne
	}
	d.Nuages = append(d.Nuages, nuageDessin{X: milieu, Y: y0 + 30, Texte: "Internet"})
	nbReseaux := 0
	for _, cl := range cadres {
		if !cl.publique {
			nbReseaux++
		}
	}
	sous := accorderTexteL(q.l, q.Tf("%d sous-réseau(x)", nbReseaux))
	d.Noeuds = append(d.Noeuds, noeud(milieu-115, y0+80, 230, false, "reseau", nomSite, sous, "", "", ""))
	d.Liens = append(d.Liens, lienDessin{D: fmt.Sprintf("M%.1f %.1f V%.1f", milieu, y0+46, y0+80)})
	// Cadres en grille (4 par ligne) ; une ligne incomplète est centrée si
	// c'est la seule, sinon alignée à gauche (le tronc passe entre la 2e et
	// la 3e colonne).
	xg := x0 + (l-(parLigne*lCadre+(parLigne-1)*ecart))/2
	if len(cadres) < parLigne {
		xg = x0 + (l-(float64(len(cadres))*lCadre+float64(len(cadres)-1)*ecart))/2
	}
	y := y0 + 184
	yBus := y0 + 160
	for debut := 0; debut < len(cadres); debut += parLigne {
		ligne := cadres[debut:min(debut+parLigne, len(cadres))]
		hLigne := 0.0
		var xs []float64
		for i, cl := range ligne {
			x := xg + float64(i)*(lCadre+ecart)
			xs = append(xs, x+lCadre/2)
			h := c.cadreLogique(q, e, d, cl, x, y, lCadre, etats)
			hLigne = max(hLigne, h)
		}
		// Trait du site (ou de la ligne précédente) vers cette ligne.
		yHaut := y0 + 128
		if debut > 0 {
			yHaut = y - 48
		}
		sel := func(i int) string {
			if ligne[i].cle == e.sel {
				return "choisi"
			}
			// Descente vers le cadre à la couleur de son VLAN (SPEC § 254.1).
			if !ligne[i].publique {
				if cl := etats.palette.classe(ligne[i].reseau.VLAN); cl != "" {
					return "vlan " + cl
				}
			}
			return ""
		}
		d.Liens = append(d.Liens, bus(milieu, yHaut, yBus, y, xs, sel)...)
		y += hLigne + 48
		yBus = y - 24
	}
	return y - 30
}

// cadreLogique : dessine un sous-réseau et ses puces ; renvoie sa hauteur.
func (c *Console) cadreLogique(q *req, e etatSchema, d *dessinSchema, cl cadreLogique, x, y, l float64, etats etatsAlertes) float64 {
	titre, sous := q.titreCadre(cl)
	cd := cadreDessin{X: x, Y: y, L: l, Titre: abreger(titre, 28), Sous: sous, Aide: titre, JaugePct: -1, Lien: e.lien(cl.cle, "")}
	if !cl.publique {
		cd.JaugePct = cl.reseau.Pct
		cd.Pct = q.Tf("%d %% utilisé", cl.reseau.Pct)
	} else {
		cd.Pct = accorderTexteL(q.l, q.Tf("%d adresse(s)", len(cl.adresses)))
	}
	if cl.cle == e.sel {
		cd.Classe = "choisi"
	}
	if !cl.publique {
		if cd.Couleur = etats.palette.classe(cl.reseau.VLAN); cd.Couleur != "" {
			cd.Classe = strings.TrimSpace(cd.Classe + " " + cd.Couleur)
		}
	}
	// Adresses montrées : les plus importantes (alerte, conflit, inconnue),
	// puis dans l'ordre ; affichées dans l'ordre des adresses.
	type choix struct {
		i, rang int
		classe  string
	}
	var tous []choix
	for i, a := range cl.adresses {
		cls, rang := classeAdresse(a, etats)
		tous = append(tous, choix{i, rang, cls})
	}
	montres := tous
	if len(tous) > maxAdressesCadre {
		tri := slices.Clone(tous)
		slices.SortStableFunc(tri, func(a, b choix) int { return b.rang - a.rang })
		montres = tri[:maxAdressesCadre-1]
		slices.SortFunc(montres, func(a, b choix) int { return a.i - b.i })
	}
	yy := y + 56
	for _, ch := range montres {
		a := cl.adresses[ch.i]
		lien := "/ipam/subnet?p=" + url.QueryEscape(cl.reseau.Prefixe.String()) + "#" + ancreIP(a.IP.String())
		if cl.publique {
			lien = "/ipam/subnet?p=toutes&type=publiques"
		}
		if a.Machine != "" {
			lien = e.lien("m:"+a.Machine, "")
		}
		classe := ch.classe
		if a.Machine != "" && e.sel == "m:"+a.Machine {
			classe += " choisi"
		}
		fin := finAdresse(a.IP, cl.reseau.Prefixe)
		pu := puce(x+10, yy, l-20, q.nomAdresse(a), fin, strings.TrimSpace(classe), lien)
		pu.Mono = true // adresse en police à chasse fixe (SPEC § 254.5)
		d.Puces = append(d.Puces, pu)
		yy += pasPuce
	}
	if reste := len(tous) - len(montres); reste > 0 {
		lien := "/ipam/subnet?p=" + url.QueryEscape(cl.reseau.Prefixe.String())
		if cl.publique {
			lien = "/ipam/subnet?p=toutes&type=publiques"
		}
		d.Puces = append(d.Puces, puce(x+10, yy, l-20, q.Tf("+ %d autres", reste), q.T("IPAM ›"), "plus", lien))
		yy += pasPuce
	}
	if len(tous) == 0 {
		d.Puces = append(d.Puces, puce(x+10, yy, l-20, q.T("aucune adresse vue"), "", "vide", ""))
		yy += pasPuce
	}
	cd.H = max(yy-y+6, 120)
	d.Cadres = append(d.Cadres, cd)
	return cd.H
}

// voletLogique : détail du sous-réseau ou de la machine choisi.
func (c *Console) voletLogique(q *req, e etatSchema, cadres []cadreLogique, ms []flotte.InfoMachine, etats etatsAlertes) *voletSchema {
	if m, ok := strings.CutPrefix(e.sel, "m:"); ok {
		return c.voletMachine(q, e, m, ms, cadres, etats, nil)
	}
	for _, cl := range cadres {
		if cl.cle != e.sel {
			continue
		}
		titre, _ := q.titreCadre(cl)
		v := &voletSchema{Titre: titre}
		if cl.publique {
			v.Sous = q.T("Adresses publiques hors sous-réseau")
			v.Boutons = []choixSchema{{Nom: q.T("Ouvrir dans l'IPAM"), Lien: "/ipam/subnet?p=toutes&type=publiques"}}
		} else {
			r := cl.reseau
			v.Sous = q.T("Sous-réseau")
			v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("Réseau"), Valeur: r.Prefixe.String(), Mono: true})
			if r.VLAN > 0 {
				v.Lignes = append(v.Lignes, ligneVolet{Nom: "VLAN", Valeur: strconv.Itoa(r.VLAN)})
			}
			if r.DHCPDebut != "" {
				v.Lignes = append(v.Lignes, ligneVolet{Nom: "DHCP", Valeur: r.DHCPDebut + " – " + r.DHCPFin, Mono: true})
			}
			v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("Occupation"), Valeur: fmt.Sprintf("%d / %d (%d %%)", r.Utilisees, r.Taille, r.Pct)})
			if r.Inconnues > 0 {
				v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("Inconnus"), Valeur: strconv.Itoa(r.Inconnues), Pastille: q.T("à regarder"), Classe: "attention"})
			}
			if r.Conflits > 0 {
				v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("Conflits"), Valeur: strconv.Itoa(r.Conflits), Pastille: q.T("à regarder"), Classe: "erreur"})
			}
			v.Boutons = []choixSchema{{Nom: q.T("Ouvrir dans l'IPAM"), Lien: "/ipam/subnet?p=" + url.QueryEscape(r.Prefixe.String())}}
		}
		// Machines du parc dans ce cadre, en alerte d'abord.
		var liste []elementVolet
		for _, a := range cl.adresses {
			if a.Machine == "" {
				continue
			}
			p, cls := q.pastilleMachine(etats, a.Machine)
			liste = append(liste, elementVolet{A: finAdresse(a.IP, cl.reseau.Prefixe), B: a.Machine, Pastille: p, Classe: cls, Lien: e.lien("m:"+a.Machine, "")})
		}
		slices.SortStableFunc(liste, func(a, b elementVolet) int { return rangClasse(b.Classe) - rangClasse(a.Classe) })
		v.ListeTitre = q.Tf("Machines du parc (%d)", len(liste))
		if len(liste) > 8 {
			v.Plus = q.Tf("+ %d autres", len(liste)-8)
			liste = liste[:8]
		}
		v.Liste = liste
		return v
	}
	return nil
}

// rangClasse : ordre des pastilles (erreur d'abord).
func rangClasse(c string) int {
	switch c {
	case "erreur":
		return 2
	case "attention":
		return 1
	}
	return 0
}

// voletMachine : détail d'une machine du parc (vues logique et hébergement).
func (c *Console) voletMachine(q *req, e etatSchema, nom string, ms []flotte.InfoMachine, cadres []cadreLogique, etats etatsAlertes, h *hebergement) *voletSchema {
	i := slices.IndexFunc(ms, func(m flotte.InfoMachine) bool { return m.Nom == nom })
	if i < 0 {
		return nil
	}
	m := ms[i]
	v := &voletSchema{Titre: m.Nom, Sous: q.T("Machine du parc")}
	if m.Site != "" {
		v.Sous += " · " + q.Tf("site %s", m.Site)
	}
	p, cls := q.pastilleMachine(etats, m.Nom)
	v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("État"), Pastille: p, Classe: cls})
	if n := etats.nb[m.Nom]; n > 0 {
		v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("Alertes"), Valeur: strconv.Itoa(n), Lien: "/alerts?q=" + url.QueryEscape(m.Nom)})
	}
	var ips []string
	for _, cl := range cadres {
		for _, a := range cl.adresses {
			if a.Machine == m.Nom && len(ips) < 4 {
				ips = append(ips, a.IP.String())
			}
		}
	}
	if len(ips) > 0 {
		v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("Adresses"), Valeur: strings.Join(ips, ", "), Mono: true})
	} else if m.DerniereIP != "" {
		v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("Dernière adresse"), Valeur: m.DerniereIP, Mono: true})
	}
	if h != nil {
		if hote := h.hotes[m.Nom]; hote != nil {
			for _, p := range hote.plateformes() {
				v.Lignes = append(v.Lignes, ligneVolet{Nom: p, Valeur: q.compteHote(hote, p)})
			}
			v.ListeTitre, v.Liste, v.Plus = c.listeConteneursVolet(q, hote.conteneurs, etats)
		}
		v.Lignes = append(v.Lignes, c.lignesHyperviseur(q, m.Nom)...)
		if v.ListeTitre == "" {
			v.ListeTitre, v.Liste, v.Plus = c.banquesVolet(q, m.Nom)
		}
		if inv := h.invitDe[m.Nom]; inv != nil {
			lien := e.lien("g:"+inv.hote+"/"+inv.id, "")
			if h.hotes[inv.hote] == nil { // hôte d'un autre site, pas dessiné
				lien = "/machines/" + url.PathEscape(inv.hote)
			}
			v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("Tourne sur"), Valeur: q.Tf("%s %s sur %s", inv.typeAffiche(), inv.id, inv.hote), Lien: lien})
		}
	}
	v.Boutons = []choixSchema{{Nom: q.T("Ouvrir la fiche"), Lien: "/machines/" + url.PathEscape(m.Nom)}}
	return v
}

// --- Vue hébergement --------------------------------------------------------------------

// invite : une VM ou un conteneur système (LXC…) d'un hôte, quelle que
// soit la plateforme qui l'a fait connaître (SPEC § 214.4 : générique).
type invite struct {
	plateforme           string // Proxmox aujourd'hui ; libvirt, Hyper-V, ESXi… ensuite
	hote, id, genre, nom string // genre : qemu, lxc, vm, ct… (genresInvites)
	enMarche             bool
	sansSauvegarde       bool
	coeurs               float64
	memMax, mem          float64
	machine              string        // machine du parc qui tourne dedans (même nom)
	systeme              string        // système invité annoncé par l'hyperviseur (ESXi, Hyper-V)
	outils               string        // outils invité : ok, absents, anciens ("" : inconnu)
	sauvegardeInconnue   bool          // la plateforme ne dit rien des sauvegardes
	cpu                  float64       // processeur utilisé, 0 à 1 (-1 : inconnu)
	instantanes          int           // instantanés (ESXi) ou points de contrôle (Hyper-V)
	ageInstantane        time.Duration // âge du plus ancien (0 : aucun)
	instantanesConnus    bool          // la plateforme les compte (ESXi, Hyper-V, libvirt, Incus…)
	macs                 []string      // adresses des cartes réseau (Proxmox, SPEC § 241)
}

// machinesParMac : machine du parc qui tourne dans chaque invité, trouvée
// par l'adresse MAC de ses cartes (SPEC § 241). Plus sûr que le nom : la
// VM « dhcp-dns01 » de Proxmox est la machine « dhcpdns01 ». Une adresse
// vue sur deux invités (VM clonée, migration en cours) ne relie rien.
// macParc : adresse MAC → machine du parc (agents, IPAM).
func machinesParMac(invs []*invite, macParc map[string]string) map[*invite]string {
	if len(macParc) == 0 {
		return nil
	}
	parMac := map[string]*invite{}
	doublons := map[string]bool{}
	for _, inv := range invs {
		for _, m := range inv.macs {
			m = macNorm(m)
			if m == "" {
				continue
			}
			if autre, deja := parMac[m]; deja && autre != inv {
				doublons[m] = true
			}
			parMac[m] = inv
		}
	}
	out := map[*invite]string{}
	for m, inv := range parMac {
		machine, ok := macParc[m]
		if !ok || doublons[m] || machine == inv.hote {
			continue
		}
		if avant, deja := out[inv]; deja && avant != machine {
			out[inv] = "" // deux machines pour un invité : on ne devine pas
			continue
		}
		out[inv] = machine
	}
	for inv, machine := range out {
		if machine == "" {
			delete(out, inv)
		}
	}
	return out
}

// ageMaxInstantane : au-delà, un instantané est signalé (règle
// InstantaneAncien, SPEC § 214.8) : il grossit sans fin et ralentit la VM.
const ageMaxInstantane = 7 * 24 * time.Hour

// instantaneAncien : la VM a un instantané de plus de 7 jours.
func (inv *invite) instantaneAncien() bool { return inv.ageInstantane > ageMaxInstantane }

// nomInstantanes : vocabulaire de la plateforme.
func (inv *invite) nomInstantanes() string {
	if inv.plateforme == plateformesGeneriques["hyperv"] {
		return "Points de contrôle"
	}
	return "Instantanés"
}

// genreInvite : libellé, icône et rang d'affichage d'un genre d'invité.
type genreInvite struct {
	libelle, icone string
	rang           int
}

// genresInvites : genres connus, toutes plateformes confondues. Une
// plateforme nouvelle réutilise ces genres (ou en ajoute un ici) : le
// dessin, les couleurs et le volet ne changent pas.
var genresInvites = map[string]genreInvite{
	"qemu": {"VM", "ecran", 0}, // Proxmox, libvirt/KVM
	"vm":   {"VM", "ecran", 0}, // Hyper-V, ESXi, bhyve…
	"lxc":  {"LXC", "conteneur", 1},
	"ct":   {"CT", "conteneur", 1}, // Incus/LXD, systemd-nspawn, jails…
}

// genreConnu : le genre vient d'une plateforme connue (étiquette « type »
// d'une alerte d'invité).
func genreConnu(g string) bool { _, ok := genresInvites[g]; return ok }

func (i *invite) genreInfo() genreInvite {
	if g, ok := genresInvites[i.genre]; ok {
		return g
	}
	return genreInvite{libelle: strings.ToUpper(i.genre), icone: "ecran", rang: 2}
}

func (i *invite) typeAffiche() string { return i.genreInfo().libelle }

// typeEtId : « VM 101 » ; « VM » seul quand l'identifiant est long
// (GUID d'Hyper-V) ou n'est que le nom (libvirt, Incus, nspawn).
func (i *invite) typeEtId() string {
	if len(i.id) > 8 || i.id == i.nom || strings.HasSuffix(i.id, "/"+i.nom) {
		return i.typeAffiche()
	}
	return i.typeAffiche() + " " + i.id
}

// hoteSchema : une machine qui héberge des invités ou des conteneurs.
type hoteSchema struct {
	m          flotte.InfoMachine
	invites    []*invite
	conteneurs []ligneConteneur
	sansAgent  bool // équipement relevé par le collecteur (ESXi : API vSphere), sans agent
	podman     bool // conteneurs servis par Podman (API compatible Docker)
}

// plateformeConteneurs : nom affiché des hôtes de conteneurs (métriques
// node_docker_* : Docker, ou Podman par son API compatible, reconnu par
// mirador_conteneurs_moteur_info, SPEC § 214.10).
const (
	plateformeConteneurs = "Docker"
	plateformePodman     = "Podman"
)

// moteurConteneurs : « Docker » ou « Podman ».
func (x *hoteSchema) moteurConteneurs() string {
	if x.podman {
		return plateformePodman
	}
	return plateformeConteneurs
}

// plateformes : plateformes de l'hôte, dans l'ordre (invités d'abord).
func (x *hoteSchema) plateformes() []string {
	var out []string
	for _, inv := range x.invites {
		if !slices.Contains(out, inv.plateforme) {
			out = append(out, inv.plateforme)
		}
	}
	if len(x.conteneurs) > 0 {
		out = append(out, x.moteurConteneurs())
	}
	return out
}

// compteHote : « 5 VM · 1 LXC » ou « 3 conteneurs » pour une plateforme.
func (q *req) compteHote(x *hoteSchema, plateforme string) string {
	if len(x.conteneurs) > 0 && plateforme == x.moteurConteneurs() {
		return accorderTexteL(q.l, q.Tf("%d conteneur(s)", len(x.conteneurs)))
	}
	type part struct {
		g genreInvite
		n int
	}
	var parts []part
	for _, inv := range x.invites {
		if inv.plateforme != plateforme {
			continue
		}
		g := inv.genreInfo()
		i := slices.IndexFunc(parts, func(p part) bool { return p.g.libelle == g.libelle })
		if i < 0 {
			parts = append(parts, part{g: g})
			i = len(parts) - 1
		}
		parts[i].n++
	}
	slices.SortStableFunc(parts, func(a, b part) int { return a.g.rang - b.g.rang })
	morceaux := make([]string, len(parts))
	for i, p := range parts {
		morceaux[i] = strconv.Itoa(p.n) + " " + p.g.libelle
	}
	return strings.Join(morceaux, " · ")
}

// sousHote : « Proxmox · 5 VM · 1 LXC », « Docker · 3 conteneurs », ou
// « Proxmox + Docker · 2 VM · 4 conteneurs » pour un hôte qui a les deux.
func (q *req) sousHote(x *hoteSchema) string {
	ps := x.plateformes()
	comptes := make([]string, len(ps))
	for i, p := range ps {
		comptes[i] = q.compteHote(x, p)
	}
	sous := strings.Join(ps, " + ") + " · " + strings.Join(comptes, " · ")
	if x.sansAgent { // équipement lu par le collecteur : API vSphere pour un ESXi
		if slices.Contains(ps, plateformesGeneriques["esxi"]) {
			sous += " · vSphere"
		} else {
			sous += " · " + q.T("SNMP")
		}
	}
	return sous
}

// hebergement : tout ce que la vue dessine.
type hebergement struct {
	hotes   map[string]*hoteSchema // par nom de machine
	ordre   []string               // hôtes dessinés, dans l'ordre
	invitDe map[string]*invite     // machine du parc → l'invité où elle tourne
	cont    map[string][]ligneConteneur
	seules  []flotte.InfoMachine
}

// cleNom : nom comparable (minuscules, sans le domaine).
func cleNom(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if i := strings.IndexByte(s, '.'); i > 0 {
		s = s[:i]
	}
	return s
}

// sourceInvites : une plateforme qui fait connaître des invités (VM,
// conteneurs système). Chaque source rend des invités au même format ;
// « hote » est le nom de la machine du parc (étiquette instance de son
// agent). Ajouter une plateforme = ajouter une source ici (SPEC § 214.4).
type sourceInvites func(c *Console, ctx context.Context, q *req) []*invite

var sourcesInvites = []sourceInvites{
	(*Console).invitesProxmox,
	(*Console).invitesGeneriques,
}

// plateformesGeneriques : nom affiché de l'étiquette « plateforme » des
// séries mirador_invite_* (format commun, SPEC § 214.8). Une valeur
// inconnue est affichée telle quelle.
var plateformesGeneriques = map[string]string{
	"esxi":    "ESXi",
	"hyperv":  "Hyper-V",
	"libvirt": "KVM", // libvirt/KVM (agent Linux, SPEC § 214.10)
	"incus":   "Incus",
	"lxd":     "LXD",
	"lxc":     "LXC", // LXC seul (sans Incus ni LXD)
	"nspawn":  "nspawn",
}

// invitesGeneriques : invités au format commun mirador_invite_* : ESXi
// (collecteur, API vSphere), Hyper-V (agent Windows), libvirt/KVM, Incus,
// LXD, LXC et nspawn (agent Linux), et toute plateforme future qui suit ce
// format, sans code de plus ici.
func (c *Console) invitesGeneriques(ctx context.Context, q *req) []*invite {
	cle := func(inst, id string) string { return inst + "\x00" + id }
	par := map[string]*invite{}
	var out []*invite
	ech, err := c.instantParc(ctx, `max by (instance, plateforme, id, type, nom, systeme, outils) (mirador_invite_info)`, q.t)
	if err != nil {
		return nil
	}
	for _, x := range ech {
		e := x.Etiquettes
		k := cle(e.Get("instance"), e.Get("id"))
		if par[k] != nil || e.Get("id") == "" {
			continue
		}
		plat := e.Get("plateforme")
		if n, ok := plateformesGeneriques[plat]; ok {
			plat = n
		}
		inv := &invite{plateforme: plat, hote: e.Get("instance"), id: e.Get("id"), genre: e.Get("type"), nom: e.Get("nom"),
			systeme: e.Get("systeme"), outils: e.Get("outils"), sauvegardeInconnue: true, cpu: -1}
		par[k] = inv
		out = append(out, inv)
	}
	valeurs := func(expr string, f func(*invite, float64)) {
		ech, err := c.instantParc(ctx, expr, q.t)
		if err != nil {
			return
		}
		for _, x := range ech {
			if inv := par[cle(x.Etiquettes.Get("instance"), x.Etiquettes.Get("id"))]; inv != nil && !math.IsNaN(x.Valeur) {
				f(inv, x.Valeur)
			}
		}
	}
	valeurs(`max by (instance, id) (mirador_invite_en_marche)`, func(i *invite, v float64) { i.enMarche = v == 1 })
	valeurs(`max by (instance, id) (mirador_invite_coeurs)`, func(i *invite, v float64) { i.coeurs = v })
	valeurs(`max by (instance, id) (mirador_invite_memoire_max_octets)`, func(i *invite, v float64) { i.memMax = v })
	valeurs(`max by (instance, id) (mirador_invite_memoire_octets)`, func(i *invite, v float64) { i.mem = v })
	valeurs(`max by (instance, id) (mirador_invite_cpu_ratio)`, func(i *invite, v float64) { i.cpu = v })
	valeurs(`max by (instance, id) (mirador_invite_instantanes)`, func(i *invite, v float64) {
		i.instantanes, i.instantanesConnus = int(v), true
	})
	valeurs(`min by (instance, id) (mirador_invite_instantane_plus_ancien_horodatage)`, func(i *invite, v float64) {
		if v > 0 {
			i.ageInstantane = max(q.t.Sub(time.Unix(int64(v), 0)), time.Second)
		}
	})
	return out
}

// lireInvites : invités de toutes les sources, rangés par hôte, genre
// (VM avant conteneurs système) puis numéro.
func (c *Console) lireInvites(ctx context.Context, q *req) []*invite {
	if c.lecteur == nil {
		return nil
	}
	var out []*invite
	for _, src := range sourcesInvites {
		out = append(out, src(c, ctx, q)...)
	}
	slices.SortStableFunc(out, func(a, b *invite) int {
		if r := a.genreInfo().rang - b.genreInfo().rang; r != 0 {
			return r
		}
		x, ex := strconv.Atoi(a.id)
		y, ey := strconv.Atoi(b.id)
		if ex == nil && ey == nil && x != y {
			return x - y
		}
		return strings.Compare(a.id, b.id)
	})
	return out
}

// invitesProxmox : source Proxmox (métriques mirador_pve_invite_* de
// l'agent ; une requête par mesure, gardées 20 s dans le cache des
// requêtes).
func (c *Console) invitesProxmox(ctx context.Context, q *req) []*invite {
	cle := func(inst, id string) string { return inst + "\x00" + id }
	par := map[string]*invite{}
	var out []*invite
	if ech, err := c.instantParc(ctx, `max by (instance, id, type, nom) (mirador_pve_invite_info)`, q.t); err == nil {
		for _, x := range ech {
			k := cle(x.Etiquettes.Get("instance"), x.Etiquettes.Get("id"))
			if par[k] != nil {
				continue
			}
			inv := &invite{plateforme: "Proxmox", hote: x.Etiquettes.Get("instance"), id: x.Etiquettes.Get("id"), genre: x.Etiquettes.Get("type"), nom: x.Etiquettes.Get("nom"), cpu: -1}
			par[k] = inv
			out = append(out, inv)
		}
	}
	valeurs := func(expr string, f func(*invite, float64)) {
		ech, err := c.instantParc(ctx, expr, q.t)
		if err != nil {
			return
		}
		for _, x := range ech {
			if inv := par[cle(x.Etiquettes.Get("instance"), x.Etiquettes.Get("id"))]; inv != nil && !math.IsNaN(x.Valeur) {
				f(inv, x.Valeur)
			}
		}
	}
	valeurs(`max by (instance, id) (mirador_pve_invite_en_marche)`, func(i *invite, v float64) { i.enMarche = v == 1 })
	valeurs(`max by (instance, id) (mirador_pve_invite_sans_sauvegarde == 1)`, func(i *invite, _ float64) { i.sansSauvegarde = true })
	valeurs(`max by (instance, id) (mirador_pve_invite_coeurs)`, func(i *invite, v float64) { i.coeurs = v })
	valeurs(`max by (instance, id) (mirador_pve_invite_memoire_max_octets)`, func(i *invite, v float64) { i.memMax = v })
	valeurs(`max by (instance, id) (mirador_pve_invite_memoire_octets)`, func(i *invite, v float64) { i.mem = v })
	// Processeur utilisé (barres du schéma, SPEC § 254.5) : secondes de
	// processeur par seconde, rapportées aux cœurs de l'invité.
	valeurs(`max by (instance, id) (rate(mirador_pve_invite_cpu_secondes_total[5m]))`, func(i *invite, v float64) {
		if i.coeurs > 0 {
			i.cpu = v / i.coeurs
		}
	})
	// Adresses MAC des cartes (assistant root au format 10, SPEC § 241).
	if ech, err := c.instantParc(ctx, `max by (instance, id, mac) (mirador_pve_invite_mac)`, q.t); err == nil {
		for _, x := range ech {
			if inv := par[cle(x.Etiquettes.Get("instance"), x.Etiquettes.Get("id"))]; inv != nil && len(inv.macs) < 32 {
				if m := macNorm(x.Etiquettes.Get("mac")); m != "" {
					inv.macs = append(inv.macs, m)
				}
			}
		}
	}
	return out
}

// construireHebergement : hôtes du site, invités reliés aux machines du
// parc par le nom, machines sans rien.
func (c *Console) construireHebergement(ctx context.Context, q *req, site string, ms []flotte.InfoMachine) *hebergement {
	h := &hebergement{hotes: map[string]*hoteSchema{}, invitDe: map[string]*invite{}, cont: map[string][]ligneConteneur{}}
	parNom := map[string]flotte.InfoMachine{}
	noms := nomsMachines{}
	for _, m := range ms {
		if m.Statut != "approuvee" {
			continue
		}
		parNom[m.Nom] = m
		noms.ajouter(m.Nom)
	}
	dansSite := func(nom string) bool {
		m, ok := parNom[nom]
		return ok && (site == "" || m.Site == site)
	}
	for _, l := range c.conteneursDuParc(ctx, q.t) {
		h.cont[l.Machine] = append(h.cont[l.Machine], l)
	}
	invs := c.lireInvites(ctx, q)
	// Machines du parc par adresse MAC (agents) : une VM nommée autrement
	// dans l'hyperviseur reste reliée à sa machine (SPEC § 241). Requête
	// faite seulement s'il y a des adresses d'invités à comparer.
	var parMac map[*invite]string
	if slices.ContainsFunc(invs, func(i *invite) bool { return len(i.macs) > 0 }) {
		macParc := map[string]string{}
		c.lireEchantillons(ctx, q.t, `max by (instance, mac) (mirador_adresse_info{mac!=""})`, func(e map[string]string, _ float64) {
			if _, ok := parNom[e["instance"]]; ok {
				if m := macNorm(e["mac"]); m != "" {
					macParc[m] = e["instance"]
				}
			}
		})
		parMac = machinesParMac(invs, macParc)
	}
	lieParMac := map[string]bool{} // l'adresse MAC passe avant le nom
	for _, nom := range parMac {
		lieParMac[nom] = true
	}
	for _, inv := range invs {
		if _, ok := parNom[inv.hote]; !ok {
			continue
		}
		nom := parMac[inv]
		if nom == "" {
			if n := noms.trouver(inv.nom); n != inv.hote && !lieParMac[n] {
				nom = n
			}
		}
		// Deux invités pour une machine (VM restaurée ou copiée à côté de
		// l'original) : elle tourne dans celui qui est en marche, l'autre
		// reste un invité sans machine.
		if nom != "" {
			if x := h.invitDe[nom]; x == nil || !x.enMarche && inv.enMarche {
				if x != nil {
					x.machine = ""
				}
				inv.machine, h.invitDe[nom] = nom, inv
			}
		}
		if dansSite(inv.hote) {
			hote := h.hote(parNom[inv.hote])
			hote.invites = append(hote.invites, inv)
		}
	}
	// Une machine n'est rangée sous sa VM que si l'hôte est dessiné : dans un
	// autre site que lui, elle est montrée seule (elle disparaissait).
	sousHote := func(nom string) bool {
		inv := h.invitDe[nom]
		return inv != nil && dansSite(inv.hote)
	}
	for nom, ls := range h.cont {
		if sousHote(nom) || !dansSite(nom) {
			continue // rangés sous leur VM
		}
		h.hote(parNom[nom]).conteneurs = ls
	}
	// Hôtes de conteneurs servis par Podman (sinon : Docker).
	if ech, err := c.instant(ctx, `max by (instance) (mirador_conteneurs_moteur_info{moteur="podman"})`, q.t); err == nil {
		for _, x := range ech {
			if hote := h.hotes[x.Etiquettes.Get("instance")]; hote != nil {
				hote.podman = true
			}
		}
	}
	// Ordre : hôtes d'invités d'abord (les plus chargés d'abord), puis hôtes
	// de conteneurs, par nom.
	for nom := range h.hotes {
		h.ordre = append(h.ordre, nom)
	}
	slices.SortFunc(h.ordre, func(a, b string) int {
		x, y := h.hotes[a], h.hotes[b]
		if (len(x.invites) > 0) != (len(y.invites) > 0) {
			if len(x.invites) > 0 {
				return -1
			}
			return 1
		}
		if len(x.invites) != len(y.invites) {
			return len(y.invites) - len(x.invites)
		}
		return strings.Compare(a, b)
	})
	for _, m := range ms {
		if m.Statut == "approuvee" && dansSite(m.Nom) && h.hotes[m.Nom] == nil && !sousHote(m.Nom) {
			h.seules = append(h.seules, m)
		}
	}
	return h
}

func (h *hebergement) hote(m flotte.InfoMachine) *hoteSchema {
	if x := h.hotes[m.Nom]; x != nil {
		return x
	}
	x := &hoteSchema{m: m, sansAgent: m.Type == "equipement"}
	h.hotes[m.Nom] = x
	return x
}

func (c *Console) vueHebergement(q *req, e etatSchema, d *donneesSchema, ms []flotte.InfoMachine, donnees *ipam.Donnees, etats etatsAlertes) {
	h := c.construireHebergement(q.r.Context(), q, e.site, ms)
	// Chiffres du haut.
	nbInv, nbInvMarche, nbCont, nbContMarche := 0, 0, 0, 0
	var plats []string          // plateformes, dans l'ordre d'apparition
	parPlat := map[string]int{} // hôtes par plateforme
	var sansSauv []string
	nonSuivies, suivies := 0, 0
	var genres []string // libellés des genres vus (VM, LXC, CT…), dans l'ordre
	vuGenre := map[string]bool{}
	compterConteneurs := func(ls []ligneConteneur) {
		for _, l := range ls {
			nbCont++
			if l.EnMarche {
				nbContMarche++
			}
		}
	}
	for _, nom := range h.ordre {
		x := h.hotes[nom]
		for _, p := range x.plateformes() {
			if parPlat[p] == 0 {
				plats = append(plats, p)
			}
			parPlat[p]++
		}
		compterConteneurs(x.conteneurs)
		for _, inv := range x.invites {
			nbInv++
			if inv.enMarche {
				nbInvMarche++
			}
			if inv.sansSauvegarde {
				sansSauv = append(sansSauv, inv.nom)
			}
			if inv.sauvegardeInconnue {
				nonSuivies++
			} else {
				suivies++
			}
			if g := inv.genreInfo().libelle; !vuGenre[g] {
				vuGenre[g] = true
				genres = append(genres, g)
			}
			if inv.machine != "" {
				compterConteneurs(h.cont[inv.machine])
			}
		}
	}
	// Chiffres adaptés à ce qui existe (SPEC § 214.8) : une case n'est
	// montrée que si le parc a de quoi la remplir.
	basHotes := basPlateformes(plats, parPlat)
	if n := nbSites(h.sitesVus()); e.site == "" && n > 1 {
		basHotes += " · " + q.Tf("sur %d sites", n)
	}
	d.Chiffres = []chiffreSchema{{Titre: q.T("Hôtes"), Valeur: strconv.Itoa(len(h.ordre)), Bas: basHotes}}
	if nbInv > 0 {
		slices.SortStableFunc(genres, func(a, b string) int { return rangLibelle(a) - rangLibelle(b) })
		titre := q.T("VM")
		if len(genres) > 0 {
			titre = strings.Join(genres, " "+q.T("et")+" ")
		}
		d.Chiffres = append(d.Chiffres, chiffreSchema{Titre: titre, Valeur: strconv.Itoa(nbInv), Bas: accorderTexteL(q.l, q.Tf("%d en marche · %d arrêtée(s)", nbInvMarche, nbInv-nbInvMarche))})
	}
	if nbCont > 0 {
		d.Chiffres = append(d.Chiffres, chiffreSchema{Titre: q.T("Conteneurs"), Valeur: strconv.Itoa(nbCont), Bas: accorderTexteL(q.l, q.Tf("%d en marche · %d arrêté(s)", nbContMarche, nbCont-nbContMarche)), Lien: "/containers"})
	}
	// Sauvegardes : seulement si une plateforme les suit (Proxmox).
	if suivies > 0 {
		basSauv := q.T("VM et LXC couvertes")
		if len(sansSauv) > 0 {
			basSauv = sansSauv[0]
			if len(sansSauv) > 1 {
				basSauv += " " + q.Tf("et %d autres", len(sansSauv)-1)
			}
		}
		if nonSuivies > 0 {
			// ESXi, Hyper-V : la plateforme ne dit rien des sauvegardes.
			basSauv += " · " + accorderTexteL(q.l, q.Tf("%d VM non suivie(s)", nonSuivies))
		}
		ch := chiffreSchema{Titre: q.T("Sans sauvegarde"), Valeur: strconv.Itoa(len(sansSauv)), Bas: basSauv, Lien: c.lienSansSauvegarde()}
		if len(sansSauv) > 0 {
			ch.Classe = "attention"
		}
		d.Chiffres = append(d.Chiffres, ch)
	}
	if len(h.ordre) == 0 && len(h.seules) == 0 {
		d.Message = q.T("Rien à montrer : aucune machine dans ce site.")
		if !slices.ContainsFunc(ms, func(m flotte.InfoMachine) bool { return m.Statut == "approuvee" }) {
			d.Message = q.T("Aucune machine pour l'instant.")
		}
		return
	}
	if e.export == "graphe" { // export complet : tous les hôtes
		d.graphe = c.grapheHebergement(q, h, etats, e.site)
		return
	}
	if len(h.ordre) > maxHotes {
		d.Reste = accorderTexteL(q.l, q.Tf("%d hôte(s) non dessiné(s) : choisir un site.", len(h.ordre)-maxHotes))
		h.ordre = h.ordre[:maxHotes]
	}
	d.Dessin = c.dessinHebergement(q, e, h, etats)
	if e.export == "" {
		d.Volet = c.voletHebergement(q, e, h, ms, donnees, etats)
	}
}

// rangLibelle : rang d'affichage d'un libellé de genre (VM avant LXC).
func rangLibelle(l string) int {
	r := 9
	for _, g := range genresInvites {
		if g.libelle == l {
			r = min(r, g.rang)
		}
	}
	return r
}

// sitesVus : sites des hôtes dessinés et des machines sans rien, triés ;
// "" (sans site) en dernier s'il y en a.
func (h *hebergement) sitesVus() []string {
	vu := map[string]bool{}
	for _, nom := range h.ordre {
		vu[h.hotes[nom].m.Site] = true
	}
	for _, m := range h.seules {
		vu[m.Site] = true
	}
	var out []string
	for s := range vu {
		if s != "" {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	if vu[""] {
		out = append(out, "")
	}
	return out
}

// basPlateformes : « 1 Proxmox · 2 Docker » (une part par plateforme vue).
func basPlateformes(plats []string, n map[string]int) string {
	morceaux := make([]string, len(plats))
	for i, p := range plats {
		morceaux[i] = fmt.Sprintf("%d %s", n[p], p)
	}
	return strings.Join(morceaux, " · ")
}

// pointInvite : état d'un invité (alertes de l'invité et de sa machine,
// sans sauvegarde, arrêté).
func pointInvite(inv *invite, etats etatsAlertes) (string, string) {
	g := max(etats.invites[inv.hote+"\x00"+inv.id], etats.gravite(inv.machine))
	classe := ""
	if !inv.enMarche {
		classe = "arret"
	}
	switch {
	case g > 0:
		if g == 2 {
			classe = strings.TrimSpace(classe + " panne")
		}
		return point(g), classe
	case inv.sansSauvegarde, inv.enMarche && (inv.outils == "absents" || inv.outils == "anciens"), inv.instantaneAncien():
		return "att", classe
	case !inv.enMarche, inv.machine != "" && etats.grises[inv.machine]:
		return "gris", classe
	}
	return "ok", classe
}

// sousInvite : « VM 101 · 4 vCPU · 8 Go · arrêtée · sans sauvegarde ».
func (q *req) sousInvite(inv *invite) string {
	morceaux := []string{inv.typeEtId()}
	if inv.coeurs > 0 {
		morceaux = append(morceaux, fmt.Sprintf("%g vCPU", inv.coeurs))
	}
	if inv.memMax > 0 {
		morceaux = append(morceaux, q.V(tailleLisible(int64(inv.memMax))))
	}
	if !inv.enMarche {
		morceaux = append(morceaux, q.T("arrêtée"))
	}
	if inv.sansSauvegarde {
		morceaux = append(morceaux, q.T("sans sauvegarde"))
	}
	return strings.Join(morceaux, " · ")
}

// pointConteneur : état d'un conteneur (alerte, problème, arrêté).
func pointConteneur(l ligneConteneur, etats etatsAlertes) (string, string) {
	g := etats.conteneurs[l.Machine+"\x00"+l.Nom]
	classe := ""
	if !l.EnMarche {
		classe = "arret"
	}
	switch {
	case g > 0:
		return point(g), classe
	case l.ClasseEtat == "erreur" || l.ClasseSante == "erreur":
		return "err", classe
	case l.ClasseEtat == "attention":
		return "att", classe
	case !l.EnMarche:
		return "gris", classe
	}
	return "ok", classe
}

// colonneHote : largeur de la colonne d'un hôte.
func colonneHote(x *hoteSchema) float64 {
	if len(x.invites) > 0 {
		return 270
	}
	return 230
}

func (c *Console) dessinHebergement(q *req, e etatSchema, h *hebergement, etats etatsAlertes) *dessinSchema {
	const marge = 20.0
	d := &dessinSchema{L: schemaLargeur, Aide: q.T("Schéma de l'hébergement : hôtes, VM et conteneurs")}
	y := 20.0
	sites := h.sitesVus()
	// Un seul site (ou un site choisi) : pas de cadre de site.
	if e.site != "" || len(sites) <= 1 {
		y = c.placerHotes(q, e, d, h, h.ordre, marge, schemaLargeur-2*marge, y, etats)
		if len(h.seules) > 0 {
			y = c.zoneSeules(q, e, d, h.seules, marge, schemaLargeur-2*marge, y, etats)
		}
		d.H = y
		return d
	}
	// Plusieurs sites : un cadre par site, ses hôtes et ses machines sans
	// rien dedans (SPEC § 214.8).
	for _, site := range sites {
		var hotes []string
		for _, nom := range h.ordre {
			if h.hotes[nom].m.Site == site {
				hotes = append(hotes, nom)
			}
		}
		var seules []flotte.InfoMachine
		for _, m := range h.seules {
			if m.Site == site {
				seules = append(seules, m)
			}
		}
		titre := q.Tf("SITE %s", strings.ToUpper(site))
		if site == "" {
			titre = q.T("SANS SITE")
		}
		if len(hotes) > 0 {
			titre += " · " + strings.ToUpper(accorderTexteL(q.l, q.Tf("%d hôte(s)", len(hotes))))
		}
		iz := len(d.Zones) // le cadre du site passe sous ce qu'il contient
		y0 := y
		yy := y + 34
		if len(hotes) > 0 {
			yy = c.placerHotes(q, e, d, h, hotes, marge+12, schemaLargeur-2*marge-24, yy, etats)
		}
		if len(seules) > 0 {
			yy = c.zoneSeules(q, e, d, seules, marge+12, schemaLargeur-2*marge-24, yy, etats)
		}
		d.Zones = slices.Insert(d.Zones, iz, zoneDessin{X: marge, Y: y0, L: schemaLargeur - 2*marge, H: yy - y0, Titre: titre})
		y = yy + 20
	}
	d.H = y
	return d
}

// placerHotes : colonnes des hôtes à partir de x0, sur la largeur l ;
// renvoie le y sous la dernière ligne.
func (c *Console) placerHotes(q *req, e etatSchema, d *dessinSchema, h *hebergement, noms []string, x0, l, y float64, etats etatsAlertes) float64 {
	const ecart = 20.0
	x, hLigne := x0, 0.0
	for _, nom := range noms {
		hote := h.hotes[nom]
		lc := colonneHote(hote)
		if x+lc > x0+l && x > x0 {
			x, y, hLigne = x0, y+hLigne+30, 0
		}
		hc := c.colonneHebergement(q, e, d, h, hote, x, y, lc, etats)
		hLigne = max(hLigne, hc)
		x += lc + ecart
	}
	if len(noms) > 0 {
		y += hLigne + 30
	}
	return y
}

// colonneHebergement : un hôte et ce qu'il héberge ; renvoie la hauteur.
func (c *Console) colonneHebergement(q *req, e etatSchema, d *dessinSchema, h *hebergement, hote *hoteSchema, x, y, l float64, etats etatsAlertes) float64 {
	m := hote.m
	sous := q.sousHote(hote)
	classe := ""
	if etats.gravite(m.Nom) == 2 {
		classe = "panne"
	}
	if e.sel == "m:"+m.Nom {
		classe = strings.TrimSpace(classe + " choisi")
	}
	if cm, sm := etats.aspectMuet(q, m.Nom); cm != "" { // SPEC § 254.3, § 255.5
		classe = strings.TrimSpace(classe + " " + cm)
		sous = sm + " · " + sous
	}
	nh := noeud(x, y, l, false, "machines", m.Nom, sous, etats.pointMachine(m.Nom), classe, e.lien("m:"+m.Nom, ""))
	ch, ok := etats.charge[m.Nom]
	nh.completer(etats.ipMachine[m.Nom], ch, ok)
	nh.noterAlertes(etats.nb[m.Nom]) // SPEC § 255.6
	d.Noeuds = append(d.Noeuds, nh)
	xf, lf := x+32, l-32 // feuilles
	yy := y + hNoeud + 20
	var ys []float64
	// Invités (VM, conteneurs système), toutes plateformes.
	invites := hote.invites
	reste := 0
	if len(invites) > maxInvites && e.deplier != m.Nom {
		reste = len(invites) - (maxInvites - 1)
		invites = invites[:maxInvites-1]
	}
	for _, inv := range invites {
		pt, cl := pointInvite(inv, etats)
		cle := "g:" + inv.hote + "/" + inv.id
		if e.sel == cle {
			cl = strings.TrimSpace(cl + " choisi")
		}
		icone := inv.genreInfo().icone
		nom := inv.nom
		if nom == "" {
			nom = inv.typeAffiche() + " " + inv.id
		}
		ys = append(ys, yy)
		ni := noeud(xf, yy, lf, true, icone, nom, q.sousInvite(inv), pt, cl, e.lien(cle, ""))
		// Adresse et barres CPU et mémoire (SPEC § 254.5), si connues.
		chi := chargeInvite(inv, etats)
		ni.completer(etats.ipMachine[inv.machine], chi, chi.cpu >= 0 || chi.mem >= 0)
		d.Noeuds = append(d.Noeuds, ni)
		yy += ni.H + pasFeuille - hFeuille
		// Conteneurs de la machine qui tourne dans cette VM.
		if ls := h.cont[inv.machine]; inv.machine != "" && len(ls) > 0 {
			d.Liens = append(d.Liens, lienDessin{D: fmt.Sprintf("M%.1f %.1f V%.1f", xf+16, ni.Y+ni.H, yy), Classe: "court"})
			yy = c.groupeConteneurs(q, d, ls, inv.machine, xf+10, yy, lf-10, etats) + 8
		}
	}
	if reste > 0 {
		ys = append(ys, yy)
		d.Noeuds = append(d.Noeuds, noeud(xf, yy, lf, true, "chevron", q.Tf("+ %d autres", reste), q.T("déplier ›"), "", "plus", e.lien(e.sel, m.Nom)))
		yy += pasFeuille
	}
	// Conteneurs de l'hôte lui-même (Docker, Podman).
	if len(hote.conteneurs) > 0 {
		if len(hote.invites) > 0 {
			ys = append(ys, yy)
			yy = c.groupeConteneurs(q, d, hote.conteneurs, m.Nom, xf, yy, lf, etats) + 8
		} else {
			ls := hote.conteneurs
			plus := 0
			if len(ls) > maxConteneurs {
				plus = len(ls) - (maxConteneurs - 1)
				ls = ls[:maxConteneurs-1]
			}
			for _, l := range ls {
				pt, cl := pointConteneur(l, etats)
				ys = append(ys, yy)
				d.Noeuds = append(d.Noeuds, noeud(xf, yy, lf, true, "conteneur", l.Nom, q.sousConteneur(l), pt, cl, l.Lien()))
				yy += pasFeuille
			}
			if plus > 0 {
				ys = append(ys, yy)
				d.Noeuds = append(d.Noeuds, noeud(xf, yy, lf, true, "chevron", q.Tf("+ %d autres", plus), q.T("page Conteneurs ›"), "", "plus", "/containers?machine="+url.QueryEscape(m.Nom)))
				yy += pasFeuille
			}
		}
	}
	d.Liens = append(d.Liens, tronc(x+16, y+hNoeud, ys, hFeuille, nil)...)
	return yy - y
}

// sousConteneur : « en marche · 3 j », « arrêté ».
func (q *req) sousConteneur(l ligneConteneur) string {
	if !l.EnMarche {
		return q.T("arrêté")
	}
	s := q.T("en marche")
	if l.Depuis != "" {
		s += " · " + q.V(l.Depuis)
	}
	return s
}

// groupeConteneurs : cadre « CONTENEURS (n) » avec des puces sur deux
// colonnes ; renvoie le bas du cadre.
func (c *Console) groupeConteneurs(q *req, d *dessinSchema, ls []ligneConteneur, machine string, x, y, l float64, etats etatsAlertes) float64 {
	plus := 0
	if len(ls) > maxConteneurs {
		plus = len(ls) - (maxConteneurs - 1)
		ls = ls[:maxConteneurs-1]
	}
	lp := (l - 30) / 2
	n := len(ls)
	if plus > 0 {
		n++
	}
	lignes := (n + 1) / 2
	hg := 26 + float64(lignes)*25 + 4
	d.Groupes = append(d.Groupes, groupeDessin{X: x, Y: y, L: l, H: hg, Titre: q.Tf("CONTENEURS (%d)", len(ls)+plus)})
	for i, ct := range ls {
		cl := ""
		pt, arret := pointConteneur(ct, etats)
		switch {
		case pt == "err":
			cl = "panne"
		case pt == "att":
			cl = "attention"
		case arret != "":
			cl = "arret"
		}
		px := x + 10 + float64(i%2)*(lp+10)
		py := y + 26 + float64(i/2)*25
		p := puce(px, py, lp, ct.Nom, "", cl, ct.Lien())
		if !ct.EnMarche {
			p.Aide += " — " + q.T("arrêté") // grisé : le mot reste au survol
		}
		d.Puces = append(d.Puces, p)
	}
	if plus > 0 {
		i := len(ls)
		px := x + 10 + float64(i%2)*(lp+10)
		py := y + 26 + float64(i/2)*25
		d.Puces = append(d.Puces, puce(px, py, lp, q.Tf("+ %d autres", plus), "›", "plus", "/containers?machine="+url.QueryEscape(machine)))
	}
	return y + hg
}

// zoneSeules : machines sans VM ni conteneur ; renvoie le bas de la zone.
func (c *Console) zoneSeules(q *req, e etatSchema, d *dessinSchema, seules []flotte.InfoMachine, x0, l, y float64, etats etatsAlertes) float64 {
	const parLigne = 4 // assez large pour le nom et l'adresse
	lp := (l - 24 - float64(parLigne-1)*10) / parLigne
	ms := seules
	plus := 0
	if len(ms) > maxSeules {
		plus = len(ms) - (maxSeules - 1)
		ms = ms[:maxSeules-1]
	}
	n := len(ms)
	if plus > 0 {
		n++
	}
	lignes := (n + parLigne - 1) / parLigne
	hz := 34 + float64(lignes)*30
	d.Zones = append(d.Zones, zoneDessin{X: x0, Y: y, L: l, H: hz, Titre: q.Tf("SANS VM NI CONTENEUR (%d)", len(seules))})
	for i, m := range ms {
		cl := ""
		switch etats.gravite(m.Nom) {
		case 2:
			cl = "panne"
		case 1:
			cl = "attention"
		}
		if e.sel == "m:"+m.Nom {
			cl = strings.TrimSpace(cl + " choisi")
		}
		if cm, _ := etats.aspectMuet(q, m.Nom); cm != "" {
			cl = strings.TrimSpace(cl + " " + cm)
		}
		px := x0 + 12 + float64(i%parLigne)*(lp+10)
		py := y + 32 + float64(i/parLigne)*30
		// Point d'état et adresse (SPEC § 254.4).
		d.Puces = append(d.Puces, puceEtat(px, py, lp, m.Nom, "", etats.pointMachine(m.Nom), etats.ipMachine[m.Nom], cl, e.lien("m:"+m.Nom, "")))
	}
	if plus > 0 {
		i := len(ms)
		px := x0 + 12 + float64(i%parLigne)*(lp+10)
		py := y + 32 + float64(i/parLigne)*30
		d.Puces = append(d.Puces, puce(px, py, lp, q.Tf("+ %d autres", plus), "›", "plus", "/machines"))
	}
	return y + hz + 10
}

// voletHebergement : détail de l'hôte, de la VM ou de la machine choisie.
func (c *Console) voletHebergement(q *req, e etatSchema, h *hebergement, ms []flotte.InfoMachine, donnees *ipam.Donnees, etats etatsAlertes) *voletSchema {
	if nom, ok := strings.CutPrefix(e.sel, "m:"); ok {
		return c.voletMachine(q, e, nom, ms, cadresDeMachine(donnees, nom), etats, h)
	}
	ref, ok := strings.CutPrefix(e.sel, "g:")
	if !ok {
		return nil
	}
	hoteNom, id, ok := strings.Cut(ref, "/")
	hote := h.hotes[hoteNom]
	if !ok || hote == nil {
		return nil
	}
	i := slices.IndexFunc(hote.invites, func(inv *invite) bool { return inv.id == id })
	if i < 0 {
		return nil
	}
	inv := hote.invites[i]
	titre := inv.nom
	if titre == "" {
		titre = inv.typeAffiche() + " " + inv.id
	}
	v := &voletSchema{Titre: titre, Sous: q.Tf("%s sur %s", inv.typeEtId(), inv.hote) + " · " + inv.plateforme}
	etat, cls := q.T("en marche"), "ok"
	if !inv.enMarche {
		etat, cls = q.T("arrêtée"), ""
	}
	v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("État"), Pastille: etat, Classe: cls})
	if g := max(etats.invites[inv.hote+"\x00"+inv.id], etats.gravite(inv.machine)); g > 0 {
		p, c := q.pastilleGravite(g)
		v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("Alertes"), Pastille: p, Classe: c})
	}
	var res []string
	if inv.coeurs > 0 {
		res = append(res, fmt.Sprintf("%g vCPU", inv.coeurs))
	}
	if inv.memMax > 0 {
		res = append(res, q.V(tailleLisible(int64(inv.memMax))))
	}
	if len(res) > 0 {
		v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("Ressources"), Valeur: strings.Join(res, " · ")})
	}
	if inv.enMarche && inv.cpu >= 0 {
		v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("Processeur"), Valeur: fmt.Sprintf("%d %%", int(math.Round(100*inv.cpu)))})
	}
	if inv.enMarche && inv.memMax > 0 && inv.mem > 0 {
		v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("Mémoire"), Valeur: fmt.Sprintf("%s / %s (%d %%)", q.V(tailleLisible(int64(inv.mem))), q.V(tailleLisible(int64(inv.memMax))), int(100*inv.mem/inv.memMax))})
	}
	if inv.systeme != "" {
		v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("Système"), Valeur: inv.systeme})
	}
	switch inv.outils {
	case "ok":
		v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("Outils invité"), Pastille: q.T("en marche"), Classe: "ok"})
	case "anciens":
		v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("Outils invité"), Pastille: q.T("à mettre à jour"), Classe: "attention"})
	case "absents":
		v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("Outils invité"), Pastille: q.T("absents"), Classe: "attention"})
	}
	if l, ok := q.ligneInstantanes(inv); ok {
		v.Lignes = append(v.Lignes, l)
	}
	if inv.sansSauvegarde {
		v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("Sauvegarde"), Valeur: q.T("aucune sauvegarde planifiée"), Pastille: q.T("à regarder"), Classe: "attention", Lien: c.lienSansSauvegarde()})
	}
	if inv.sauvegardeInconnue {
		v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("Sauvegarde"), Valeur: q.T("non suivie par Mirador")})
	}
	if inv.machine != "" {
		v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("Machine du parc"), Valeur: inv.machine, Lien: e.lien("m:"+inv.machine, "")})
		v.ListeTitre, v.Liste, v.Plus = c.listeConteneursVolet(q, h.cont[inv.machine], etats)
		v.Boutons = append(v.Boutons, choixSchema{Nom: q.T("Ouvrir la fiche"), Lien: "/machines/" + url.PathEscape(inv.machine)})
	}
	v.Boutons = append(v.Boutons, choixSchema{Nom: q.T("Ouvrir l'hôte"), Lien: "/machines/" + url.PathEscape(inv.hote)})
	return v
}

// ligneInstantanes : « 2 · le plus ancien il y a 12 j » ; attention
// au-delà de 7 jours. Rien si la plateforme ne les compte pas (Proxmox).
func (q *req) ligneInstantanes(inv *invite) (ligneVolet, bool) {
	if !inv.instantanesConnus {
		return ligneVolet{}, false
	}
	l := ligneVolet{Nom: q.T(inv.nomInstantanes()), Valeur: q.T("aucun")}
	if inv.instantanes > 0 {
		l.Valeur = strconv.Itoa(inv.instantanes)
		if inv.ageInstantane > 0 {
			l.Valeur += " · " + q.Tf("le plus ancien il y a %d j", int(inv.ageInstantane.Hours()/24))
		}
		if inv.instantaneAncien() {
			l.Pastille, l.Classe = q.T("à supprimer"), "attention"
		}
	}
	return l, true
}

// listeConteneursVolet : conteneurs d'une machine (problèmes d'abord).
func (c *Console) listeConteneursVolet(q *req, ls []ligneConteneur, etats etatsAlertes) (string, []elementVolet, string) {
	if len(ls) == 0 {
		return "", nil, ""
	}
	var out []elementVolet
	for _, l := range ls {
		pt, _ := pointConteneur(l, etats)
		p, cls := q.T("en marche"), "ok"
		switch {
		case pt == "err":
			p, cls = q.T("problème"), "erreur"
		case pt == "att":
			p, cls = q.T("à regarder"), "attention"
		case !l.EnMarche:
			p, cls = q.T("arrêté"), ""
		}
		out = append(out, elementVolet{A: l.Nom, Pastille: p, Classe: cls, Lien: l.Lien()})
	}
	slices.SortStableFunc(out, func(a, b elementVolet) int { return rangClasse(b.Classe) - rangClasse(a.Classe) })
	plus := ""
	if len(out) > 8 {
		plus = q.Tf("+ %d autres", len(out)-8)
		out = out[:8]
	}
	return q.Tf("Conteneurs (%d)", len(ls)), out, plus
}

// cadresDeMachine : adresses de la machine dans l'IPAM (volet de la vue
// hébergement).
func cadresDeMachine(d *ipam.Donnees, nom string) []cadreLogique {
	if d == nil {
		return nil
	}
	var cl cadreLogique
	for _, a := range d.Toutes() {
		if a.Machine == nom && !a.Libre {
			cl.adresses = append(cl.adresses, a)
		}
	}
	return []cadreLogique{cl}
}

// lignesHyperviseur : processeur et mémoire d'un hôte ESXi (vSphere), et
// Hyper-V présent mais non lu faute de droits (SPEC § 214.8). Trois
// requêtes, gardées 20 s dans le cache, seulement à l'ouverture du volet.
func (c *Console) lignesHyperviseur(q *req, nom string) []ligneVolet {
	ctx := q.r.Context()
	sel := `{instance=` + strconv.Quote(nom) + `}`
	var out []ligneVolet
	if ech, err := c.instant(ctx, `max(last_over_time(mirador_vsphere_hote_cpu_ratio`+sel+`[10m]))`, q.t); err == nil && len(ech) == 1 && !math.IsNaN(ech[0].Valeur) {
		out = append(out, ligneVolet{Nom: q.T("Processeur hôte"), Valeur: fmt.Sprintf("%d %%", int(math.Round(100*ech[0].Valeur)))})
	}
	mem, err1 := c.instant(ctx, `sum(last_over_time(mirador_vsphere_hote_memoire_octets`+sel+`[10m]))`, q.t)
	tot, err2 := c.instant(ctx, `sum(last_over_time(mirador_vsphere_hote_memoire_max_octets`+sel+`[10m]))`, q.t)
	if err1 == nil && err2 == nil && len(mem) == 1 && len(tot) == 1 && tot[0].Valeur > 0 {
		out = append(out, ligneVolet{Nom: q.T("Mémoire hôte"), Valeur: fmt.Sprintf("%s / %s (%d %%)", q.V(tailleLisible(int64(mem[0].Valeur))),
			q.V(tailleLisible(int64(tot[0].Valeur))), int(100*mem[0].Valeur/tot[0].Valeur))})
	}
	if ech, err := c.instant(ctx, `max by (motif) (last_over_time(mirador_hyperv_releve_erreur`+sel+`[10m]))`, q.t); err == nil && len(ech) > 0 {
		l := ligneVolet{Nom: "Hyper-V", Valeur: q.T("VM non lues : erreur WMI"), Pastille: q.T("à regarder"), Classe: "attention", Lien: AdresseDocs + "aide.md#hyperv"}
		if ech[0].Etiquettes.Get("motif") == "droits" {
			l.Valeur = q.T("VM non lues : droits à donner au compte de l'agent")
		}
		out = append(out, l)
	}
	return out
}

// banquesVolet : banques de données d'un hôte ESXi (pleines d'abord).
func (c *Console) banquesVolet(q *req, nom string) (string, []elementVolet, string) {
	ctx := q.r.Context()
	sel := `{instance=` + strconv.Quote(nom) + `}`
	taille, err := c.instant(ctx, `max by (banque) (last_over_time(mirador_vsphere_banque_octets`+sel+`[10m]))`, q.t)
	if err != nil || len(taille) == 0 {
		return "", nil, ""
	}
	libre := map[string]float64{}
	if ech, err := c.instant(ctx, `max by (banque) (last_over_time(mirador_vsphere_banque_libre_octets`+sel+`[10m]))`, q.t); err == nil {
		for _, x := range ech {
			libre[x.Etiquettes.Get("banque")] = x.Valeur
		}
	}
	horsLigne := map[string]bool{}
	if ech, err := c.instant(ctx, `max by (banque) (last_over_time(mirador_vsphere_banque_accessible`+sel+`[10m])) == 0`, q.t); err == nil {
		for _, x := range ech {
			horsLigne[x.Etiquettes.Get("banque")] = true
		}
	}
	type banque struct {
		nom        string
		pct, total float64
	}
	var bs []banque
	for _, x := range taille {
		if x.Valeur > 0 {
			n := x.Etiquettes.Get("banque")
			bs = append(bs, banque{n, 100 * (1 - libre[n]/x.Valeur), x.Valeur})
		}
	}
	slices.SortFunc(bs, func(a, b banque) int { return int(math.Round(b.pct - a.pct)) })
	var out []elementVolet
	for _, b := range bs {
		e := elementVolet{A: b.nom, B: fmt.Sprintf("%d %%", int(b.pct)), B2: q.Tf("taille %s", q.V(tailleLisible(int64(b.total)))), Pastille: q.T("OK"), Classe: "ok"}
		switch {
		case horsLigne[b.nom]:
			e.Pastille, e.Classe = q.T("inaccessible"), "erreur"
		case b.pct >= 90:
			e.Pastille, e.Classe = q.T("presque pleine"), "attention"
		}
		out = append(out, e)
	}
	plus := ""
	if len(out) > 8 {
		plus = q.Tf("+ %d autres", len(out)-8)
		out = out[:8]
	}
	return q.Tf("Banques de données (%d)", len(bs)), out, plus
}
