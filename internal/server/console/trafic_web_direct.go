// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"math"
	"net/http"
	"net/url"
	"slices"
	"time"

	"mirador-stack/internal/durees"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/direct"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/traficweb"
)

// Trafic web « ● En direct » (SPEC § 219, lot 2).
//
//   - La page suit les machines qui ont un journal d'accès suivi (20 au
//     plus, filtre Machine compris). Un seul flux pour la page
//     (EventSource, GET /web-traffic/live) : le serveur demande à ces
//     agents d'ajouter le trafic web de la seconde à un relevé « réseau
//     seulement » (une seule place parmi les 50 pages en direct).
//   - Chaque seconde, le serveur additionne ce que les agents ont envoyé
//     et pousse un petit message : totaux de la seconde, sites, classements
//     des 10 dernières secondes. Les requêtes une à une sont sur la page
//     Requêtes (SPEC § 219.16 ; avant, un « défilé » de 200 lignes ici).
//   - Mêmes garde-fous que le direct des machines (SPEC § 97) : arrêt 30 s
//     après la fermeture de la page, coupure à 15 min, session revérifiée
//     toutes les 10 s. Rien n'est écrit dans la base : le hub garde 60 s
//     (le détail : 10 s).
//   - Réglage « Chemins, adresses et requêtes » décoché : les agents
//     n'envoient ni chemins, ni adresses, ni lignes ; la page le dit.

const (
	// periodeDirectTW : clé de la période « En direct ».
	periodeDirectTW = "direct"
	// fenetreRangsTW : secondes cumulées dans les classements.
	fenetreRangsTW = 10
	// histoDirectTW : historique envoyé à l'ouverture (la page garde 60 s).
	histoDirectTW = 60 * time.Second
	// sitesFluxTW : sites par message (les plus actifs de la seconde).
	sitesFluxTW = 20
	// paysCacheTW : adresses dont le pays est gardé par flux.
	paysCacheTW = 2000
)

// rythmeDirectTW : un message par seconde (variable pour les tests).
var rythmeDirectTW = time.Second

// --- Choix des machines --------------------------------------------------------------

// suivieTW : une machine du flux.
type suivieTW struct {
	nom string
	id  int64
}

// selectionDirectTW : machines suivies en direct (journal d'accès suivi,
// agent approuvé qui sait faire le direct du trafic web, non exclue),
// filtre Machine compris, par nom ; 20 au plus. anciens : machines avec un
// journal suivi mais un agent trop ancien ; trop : machines en plus des 20.
func selectionDirectTW(ms []flotte.InfoMachine, sources []machineTW, machine string) (suivies []suivieTW, anciens []string, trop int) {
	parNom := make(map[string]flotte.InfoMachine, len(ms))
	for _, m := range ms {
		parNom[m.Nom] = m
	}
	for _, s := range sources {
		if s.Exclue || (machine != "" && s.Nom != machine) {
			continue
		}
		if !slices.ContainsFunc(s.Sources, func(x sourceTW) bool { return x.Suivi }) {
			continue
		}
		m, ok := parNom[s.Nom]
		if !ok || !candidatDirectBP(m) {
			continue
		}
		if !flotte.ACapacite(m.Capacites, protocole.CapaciteDirect) || !flotte.ACapacite(m.Capacites, protocole.CapaciteTraficWeb) {
			anciens = append(anciens, m.Nom)
			continue
		}
		if len(suivies) >= direct.MaxMachinesReseau {
			trop++
			continue
		}
		suivies = append(suivies, suivieTW{m.Nom, m.ID})
	}
	return suivies, anciens, trop
}

// --- Page ----------------------------------------------------------------------------

// donneesDirectTW : la période « En direct » de la page.
type donneesDirectTW struct {
	Flux            string // "" : aucune machine en direct
	Machines        []string
	Anciens         []string
	Trop            int
	DureeMax        int
	Reste           string
	GeoIP           bool
	Classes         [][2]string
	FiltreSite      bool // classements : toute la machine (pas par site)
	LienHistorique  string
	ChampsDirect    [][2]string
	SansLignesTexte string
	// Monde : carte du monde recolorée chaque seconde (SPEC § 242) ; nil :
	// GeoIP coupée ou adresses non envoyées.
	Monde *carteTWVue
}

func (c *Console) vueDirectTW(q *req, d *donneesTW, v url.Values) {
	ms, _ := c.machines(q.r.Context())
	suivies, anciens, trop := selectionDirectTW(ms, d.Sources, d.Machine)
	x := &donneesDirectTW{Anciens: anciens, Trop: trop, DureeMax: int(dureeMaxDirect / time.Second),
		Reste:      durees.Precise(dureeMaxDirect),
		GeoIP:      c.opt.GeoIP != nil && lireInterface(q.r.Context(), c.db).GeoIP,
		Classes:    d.Classes,
		FiltreSite: d.Site != "" || d.Serveur != "", LienHistorique: lienTW(v, "periode", "15min")}
	for _, s := range suivies {
		x.Machines = append(x.Machines, s.nom)
	}
	if x.GeoIP && !d.SansDetail && d.Adresses != traficweb.AdressesAucune {
		x.Monde = carteDirectTW(q.l, c.maisonCarte(q.r.Context()))
	}
	if len(suivies) > 0 && c.opt.Direct != nil {
		w := url.Values{}
		for _, k := range []string{"machine", "serveur", "site"} {
			if val := filtreTW(v, k); val != "" {
				w.Set(k, val)
			}
		}
		x.Flux = "/web-traffic/live"
		if len(w) > 0 {
			x.Flux += "?" + w.Encode()
		}
	}
	d.Direct = x
}

// --- Flux ----------------------------------------------------------------------------

// rangTW : une entrée d'un classement envoyée à la page.
type rangTW struct {
	Nom   string `json:"nom"`
	N     int    `json:"n"`
	Pays  string `json:"pays,omitempty"`  // clients : drapeau (GeoIP du serveur)
	Fiche string `json:"fiche,omitempty"` // clients : lien vers la fiche de l'adresse
	Q4    bool   `json:"q4,omitempty"`    // clients : rien que des 4xx (balayage ?)
}

// rangsTW : classements des 10 dernières secondes.
type rangsTW struct {
	Chemins   []rangTW `json:"chemins"`
	Clients   []rangTW `json:"clients"`
	Logiciels []rangTW `json:"logiciels"`
	Methodes  []rangTW `json:"methodes"`
	Codes     []rangTW `json:"codes"`
}

// seauxFluxTW : durées par seau : jusqu'à 2,5 s (8), 5, 10, 30 s, au-delà ;
// la dernière case : au-delà de 2,5 s sans détail (agent d'avant le § 445).
const nbBornesFluxTW = protocole.DirectWebNbSeaux - 1 + protocole.DirectWebNbLongs

type seauxFluxTW [nbBornesFluxTW + 2]int

// ajouter : les durées d'un site envoyées par un agent.
func (s *seauxFluxTW) ajouter(x *protocole.DirectWebSite) {
	const c = protocole.DirectWebNbSeaux - 1
	for i, n := range x.Seaux[:c] {
		s[i] += n
	}
	reste := x.Seaux[c]
	if len(x.Longs) == 0 {
		s[nbBornesFluxTW+1] += reste
		return
	}
	for i, n := range x.Longs {
		s[c+i] += n
		reste -= n
	}
	s[nbBornesFluxTW] += reste
}

// siteFluxTW : un site pendant la seconde.
type siteFluxTW struct {
	Site    string `json:"site"`
	Serveur string `json:"serveur"`
	Machine string `json:"machine"`
	N       int    `json:"n"`
	E5      int    `json:"e5"`
	// Sx : durées de la seconde par seau (voir seauxFluxTW) :
	// la page en tire le p95 du site sur 10 s (SPEC § 219.17).
	Sx seauxFluxTW `json:"sx"`
}

// ligneFluxTW : une requête (page Requêtes).
type ligneFluxTW struct {
	T        int64   `json:"t"` // heure du serveur (ms)
	Machine  string  `json:"m"`
	Site     string  `json:"s"`
	Methode  string  `json:"me,omitempty"`
	Chemin   string  `json:"ch,omitempty"`
	Code     int     `json:"c"`
	Duree    float64 `json:"d"` // secondes ; -1 : inconnue
	Octets   int64   `json:"o"`
	Client   string  `json:"cl,omitempty"`
	Fiche    bool    `json:"f,omitempty"` // le client a une fiche que ce compte peut ouvrir
	Pays     string  `json:"p,omitempty"`
	Logiciel string  `json:"l,omitempty"`
	// Qui a répondu (protocole.OrigineApp…), et temps de l'application
	// (SPEC § 599) ; 0 : inconnu.
	Qui int     `json:"q,omitempty"`
	App float64 `json:"a,omitempty"`
}

// pointTW : le message d'une seconde.
type pointTW struct {
	T   int64                           `json:"t"`
	N   int                             `json:"n"` // requêtes
	C   [protocole.DirectWebClasses]int `json:"c"` // 2xx, 3xx, 4xx, 5xx, autre, tcp
	P50 float64                         `json:"p50"`
	P95 float64                         `json:"p95"` // -1 : durée inconnue
	// P50x, P95x : au-delà de la plus grande borne (« > 2,5 s »).
	P50x  bool         `json:"p50x,omitempty"`
	P95x  bool         `json:"p95x,omitempty"`
	Env   int64        `json:"env"` // octets envoyés
	Sites []siteFluxTW `json:"sites,omitempty"`
	Rangs *rangsTW     `json:"rangs,omitempty"`
	SansD bool         `json:"sd,omitempty"` // un agent n'envoie pas le détail
	SansA bool         `json:"sa,omitempty"` // un agent ne garde pas les adresses
	// Pays : requêtes de la seconde par pays (code ISO), d'après les
	// clients les plus actifs de chaque machine (carte du monde, SPEC § 242).
	Pays  map[string]int              `json:"pays,omitempty"`
	seaux seauxFluxTW                 `json:"-"`
	sites map[[3]string]*siteFluxTW   `json:"-"`
	rangs [5][]protocole.DirectCompte `json:"-"`
	pris  bool                        `json:"-"` // rangs reprises de cumulTW.libre
}

// filtreFluxTW : filtres Serveur et Site de la page (vides : tous).
type filtreFluxTW struct{ serveur, site string }

// cumulTW : ce qui est additionné d'une seconde à l'autre.
type cumulTW struct {
	f      filtreFluxTW
	admin  bool                // les clients mènent à leur fiche
	pays   func(string) string // client → drapeau ("" : inconnu, ou GeoIP coupée)
	fen    [][5][]protocole.DirectCompte
	paysDe map[string]string
	// somme : tables des classements, vidées et réutilisées chaque
	// seconde (SPEC § 246).
	somme [5]map[string][2]int
	// libre : listes de la seconde sortie de la fenêtre, reprises par la
	// seconde suivante (SPEC § 246 : avant, recopiées chaque seconde).
	libre [5][]protocole.DirectCompte
	// Sites de la seconde en cours : table, fiches et tri réutilisés
	// (SPEC § 246). Une seule seconde est remplie à la fois (finir avant
	// la suivante) ; seul p.Sites, neuf, sort de la seconde.
	tableSites map[[3]string]*siteFluxTW
	fiches     []*siteFluxTW
	nFiches    int
	tri        []*siteFluxTW
}

// ajouter : un relevé web d'une machine dans le message de la seconde.
func (k *cumulTW) ajouter(p *pointTW, machine string, w *protocole.DirectWeb) {
	if w == nil {
		return
	}
	if p.sites == nil {
		if k.tableSites == nil {
			k.tableSites = map[[3]string]*siteFluxTW{}
		}
		clear(k.tableSites)
		k.nFiches = 0
		p.sites = k.tableSites
	}
	p.SansD = p.SansD || w.SansDetail
	p.SansA = p.SansA || w.SansAdresses
	for _, s := range w.Sites {
		if (k.f.serveur != "" && s.Serveur != k.f.serveur) || (k.f.site != "" && s.Site != k.f.site) {
			continue
		}
		cle := [3]string{s.Site, s.Serveur, machine}
		x := p.sites[cle]
		if x == nil {
			if k.nFiches == len(k.fiches) {
				k.fiches = append(k.fiches, &siteFluxTW{})
			}
			x = k.fiches[k.nFiches]
			k.nFiches++
			*x = siteFluxTW{Site: s.Site, Serveur: s.Serveur, Machine: machine}
			p.sites[cle] = x
		}
		for i, n := range s.Classes {
			p.C[i] += n
			p.N += n
			x.N += n
		}
		x.E5 += s.Classes[3]
		p.seaux.ajouter(&s)
		x.Sx.ajouter(&s)
		p.Env += s.Envoye
	}
	// Classements : toute la machine (l'agent ne les range pas par site).
	if !p.pris {
		p.pris = true
		for i := range p.rangs {
			p.rangs[i], k.libre[i] = k.libre[i][:0], nil
		}
	}
	for i, l := range [][]protocole.DirectCompte{w.Chemins, w.Clients, w.Logiciels, w.Methodes, w.Codes} {
		p.rangs[i] = append(p.rangs[i], l...)
	}
	// Carte du monde : pays des clients (GeoIP du serveur, adresses privées
	// écartées ; le pays de chaque adresse est gardé en cache).
	if k.pays != nil {
		for _, c := range w.Clients {
			if code := codeDrapeau(k.drapeau(c.Nom)); code != "" && c.N > 0 {
				if p.Pays == nil {
					p.Pays = map[string]int{}
				}
				p.Pays[code] += c.N
			}
		}
	}
}

// drapeau : pays d'un client (adresse entière ou masquée), gardé en cache.
func (k *cumulTW) drapeau(client string) string {
	if client == "" || k.pays == nil {
		return ""
	}
	if p, ok := k.paysDe[client]; ok {
		return p
	}
	if k.paysDe == nil || len(k.paysDe) >= paysCacheTW {
		k.paysDe = map[string]string{}
	}
	p := k.pays(client)
	k.paysDe[client] = p
	return p
}

// finir : quantiles, sites triés, classements des 10 dernières secondes.
func (k *cumulTW) finir(p *pointTW, avecRangs bool) {
	p.P50, p.P95, p.P50x, p.P95x = quantilesTW(p.seaux)
	// Tri des fiches (pointeurs), puis copie des 20 premières seulement.
	k.tri = k.tri[:0]
	for _, x := range p.sites {
		k.tri = append(k.tri, x)
	}
	slices.SortFunc(k.tri, func(a, b *siteFluxTW) int {
		return cmp.Or(cmp.Compare(b.N, a.N), cmp.Compare(a.Site, b.Site), cmp.Compare(a.Serveur, b.Serveur),
			cmp.Compare(a.Machine, b.Machine))
	})
	if n := min(len(k.tri), sitesFluxTW); n > 0 {
		p.Sites = make([]siteFluxTW, n)
		for i := range p.Sites {
			p.Sites[i] = *k.tri[i]
		}
	}
	p.sites = nil // table rendue à cumulTW (reprise à la seconde suivante)
	k.fen = append(k.fen, p.rangs)
	if len(k.fen) > fenetreRangsTW {
		// La plus ancienne seconde sort : ses listes serviront à la
		// suivante ; la fenêtre est décalée sur place (pas de nouveau
		// tableau à chaque seconde).
		k.libre = k.fen[0]
		copy(k.fen, k.fen[1:])
		k.fen = k.fen[:fenetreRangsTW]
	}
	if avecRangs {
		p.Rangs = k.rangs()
	}
}

// rangs : classements cumulés sur la fenêtre (10 premiers de chacun).
func (k *cumulTW) rangs() *rangsTW {
	var r rangsTW
	listes := []*[]rangTW{&r.Chemins, &r.Clients, &r.Logiciels, &r.Methodes, &r.Codes}
	for i, l := range listes {
		if k.somme[i] == nil {
			k.somme[i] = map[string][2]int{}
		}
		somme := k.somme[i]
		clear(somme)
		for _, sec := range k.fen {
			for _, c := range sec[i] {
				x := somme[c.Nom]
				somme[c.Nom] = [2]int{x[0] + c.N, x[1] + c.E4xx}
			}
		}
		out := make([]rangTW, 0, len(somme))
		for nom, x := range somme {
			e := rangTW{Nom: nom, N: x[0]}
			if i == 1 {
				e.Q4 = x[0] >= 3 && x[1] == x[0]
			}
			out = append(out, e)
		}
		slices.SortFunc(out, func(a, b rangTW) int { return cmp.Or(cmp.Compare(b.N, a.N), cmp.Compare(a.Nom, b.Nom)) })
		if len(out) > protocole.DirectWebListe {
			out = out[:protocole.DirectWebListe]
		}
		if i == 1 {
			for j := range out {
				out[j].Pays, out[j].Fiche = k.drapeau(out[j].Nom), lienFiche(k.admin, out[j].Nom)
			}
		}
		*l = out
	}
	return &r
}

// quantilesTW : médiane et p95 d'après les seaux de la seconde, et s'ils
// sont au-delà de la plus grande borne ; -1 : aucune durée connue.
func quantilesTW(s seauxFluxTW) (p50, p95 float64, plus50, plus95 bool) {
	const courtes = protocole.DirectWebNbSeaux - 1
	sansDetail := s[nbBornesFluxTW+1]
	cumul := map[float64]float64{}
	n := 0
	for i, x := range s[:nbBornesFluxTW] {
		n += x
		switch {
		case i < courtes:
			cumul[protocole.DirectWebBornes[i]] = float64(n)
		case sansDetail == 0: // sinon : bornes que tous les agents comptent
			cumul[protocole.DirectWebBornesLongues[i-courtes]] = float64(n)
		}
	}
	n += s[nbBornesFluxTW] + sansDetail
	if n == 0 {
		return -1, -1, false, false
	}
	cumul[math.Inf(1)] = float64(n)
	arrondi := func(v float64) float64 {
		if math.IsNaN(v) {
			return -1
		}
		return math.Round(v*10000) / 10000
	}
	p50, plus50 = quantilePlusTW(0.5, cumul)
	p95, plus95 = quantilePlusTW(0.95, cumul)
	return arrondi(p50), arrondi(p95), plus50, plus95
}

// histoTW : les relevés déjà en mémoire, regroupés par seconde (heure du
// serveur), pour remplir la courbe et les classements dès l'ouverture.
func histoTW(k *cumulTW, h *direct.Hub, l []suivieTW, dernier []int64, maintenant time.Time) (pts []pointTW) {
	type releve struct {
		machine string
		w       *protocole.DirectWeb
	}
	parSeconde := map[int64][]releve{}
	depuis := maintenant.Add(-histoDirectTW).UnixMilli()
	for i, s := range l {
		for _, p := range h.WebDepuis(s.id, depuis) {
			parSeconde[p.T/1000] = append(parSeconde[p.T/1000], releve{s.nom, p.Web})
			dernier[i] = max(dernier[i], p.T)
		}
	}
	secondes := make([]int64, 0, len(parSeconde))
	for t := range parSeconde {
		secondes = append(secondes, t)
	}
	slices.Sort(secondes)
	for _, t := range secondes {
		p := pointTW{T: t * 1000}
		for _, r := range parSeconde[t] {
			k.ajouter(&p, r.machine, r.w)
		}
		k.finir(&p, false)
		pts = append(pts, p)
	}
	return pts
}

// secondeTW : le message d'une seconde : les relevés neufs (pas déjà
// envoyés) et frais (un agent arrêté ne laisse pas sa dernière seconde).
// recu : au moins un relevé neuf.
func secondeTW(k *cumulTW, h *direct.Hub, l []suivieTW, dernier []int64, t time.Time) (p pointTW, recu bool) {
	p = pointTW{T: t.UnixMilli()}
	for i, s := range l {
		for _, x := range h.WebDepuis(s.id, dernier[i]) {
			dernier[i] = max(dernier[i], x.T)
			if t.UnixMilli()-x.T > fraisDirectBP.Milliseconds() {
				continue
			}
			recu = true
			k.ajouter(&p, s.nom, x.Web)
		}
	}
	k.finir(&p, true)
	return p, recu
}

// paysTW : fonction de recherche du pays (nil : GeoIP coupée).
func (c *Console) paysTW(ctx context.Context) func(string) string {
	if c.opt.GeoIP == nil || !lireInterface(ctx, c.db).GeoIP {
		return nil
	}
	return func(client string) string {
		a, ok := protocole.AdresseClient(client)
		if !ok || a.IsPrivate() || a.IsLoopback() {
			return ""
		}
		return drapeau(c.opt.GeoIP.Pays(a))
	}
}

// fluxDirectTW : flux de la page. Les machines sont choisies ici (mêmes
// règles que la page), jamais données par la page.
func (c *Console) fluxDirectTW(q *req) {
	if c.opt.Direct == nil || !c.traficWebActif() {
		http.Error(q.w, "introuvable", http.StatusNotFound)
		return
	}
	v := q.r.URL.Query()
	ctx := q.r.Context()
	d := donneesTW{Machine: filtreTW(v, "machine")}
	c.sourcesTW(ctx, q, &d)
	ms, err := c.machines(ctx)
	if err != nil {
		http.Error(q.w, "machines illisibles", http.StatusServiceUnavailable)
		return
	}
	l, _, _ := selectionDirectTW(ms, d.Sources, d.Machine)
	if len(l) == 0 {
		http.Error(q.w, "aucune machine en direct", http.StatusConflict)
		return
	}
	ids := make([]int64, 0, len(l))
	for _, s := range l {
		ids = append(ids, s.id)
	}
	liberer, ok := placeFlux(q, c.placesDirect)
	if !ok {
		return
	}
	defer liberer()
	a, ok := c.opt.Direct.AbonnerWeb(ids)
	if !ok {
		http.Error(q.w, "trop de pages en direct", http.StatusTooManyRequests)
		return
	}
	defer c.opt.Direct.Desabonner(a)
	k := &cumulTW{f: filtreFluxTW{serveur: filtreTW(v, "serveur"), site: filtreTW(v, "site")}, pays: c.paysTW(ctx), admin: q.admin()}

	ecrire, envoyer := ouvrirFluxTW(q)
	maintenant := c.maintenant()
	dernier := make([]int64, len(l))
	pts := histoTW(k, c.opt.Direct, l, dernier, maintenant)
	debut := struct {
		Machines []string  `json:"machines"`
		Max      int       `json:"max"`
		T        int64     `json:"t"`
		Histo    []pointTW `json:"histo,omitempty"`
		Rangs    *rangsTW  `json:"rangs,omitempty"`
	}{Max: int(dureeMaxDirect / time.Second), T: maintenant.UnixMilli(), Histo: pts}
	for _, s := range l {
		debut.Machines = append(debut.Machines, s.nom)
	}
	if len(pts) > 0 {
		debut.Rangs = k.rangs()
	}
	if !envoyer("debut", debut) {
		return
	}
	fin := time.NewTimer(dureeMaxDirect)
	defer fin.Stop()
	seconde := time.NewTicker(rythmeDirectTW)
	defer seconde.Stop()
	valable := c.gardeFlux(q)
	silence := 0
	for {
		if !valable() {
			envoyer("fin", map[string]string{"raison": "session"})
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-fin.C:
			envoyer("fin", map[string]string{"raison": "15 min"})
			return
		case <-seconde.C:
		}
		p, recu := secondeTW(k, c.opt.Direct, l, dernier, c.maintenant())
		if recu {
			silence = 0
			if !envoyer("point", p) {
				return
			}
			continue
		}
		// Rien de neuf (agents pas encore réveillés) : ligne vide toutes
		// les 15 s pour garder la connexion.
		if silence++; silence >= int(battementFlux/rythmeDirectTW) {
			silence = 0
			if !ecrire(": \n\n") {
				return
			}
		}
	}
}

// postDetailTW : réglages « Chemins, adresses et requêtes » et « Adresses des
// clients » (administrateur) ; envoyés aux agents avec leur configuration.
func (c *Console) postDetailTW(q *req) {
	detail := q.r.PostFormValue("detail") == "1"
	adresses := q.r.PostFormValue("adresses")
	// Erreurs 5xx gardées 24 h (SPEC § 219.17) : seulement avec le détail ;
	// décoché, ce qui était gardé est effacé tout de suite.
	erreurs := detail && q.r.PostFormValue("erreurs_24h") == "1"
	err := c.ecrireReglagesTW(q, func(r *traficweb.Reglages) error {
		r.SansDetail = !detail
		r.Adresses = adresses
		r.Erreurs24h = erreurs
		return nil
	})
	if err == nil && !erreurs {
		err = traficweb.EffacerErreurs(q.r.Context(), c.db)
	}
	c.retour(q, retourTW(q), err, q.T("réglages du détail enregistrés ; les agents les appliquent en quelques secondes"))
}
