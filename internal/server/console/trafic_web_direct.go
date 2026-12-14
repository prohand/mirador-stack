// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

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
//     des 10 dernières secondes, nouvelles lignes du défilé.
//   - Mêmes garde-fous que le direct des machines (SPEC § 97) : arrêt 30 s
//     après la fermeture de la page, coupure à 15 min, session revérifiée
//     toutes les 10 s. Rien n'est écrit dans la base : le hub garde 60 s
//     (le détail : 10 s).
//   - Réglage « Chemins, adresses et défilé » décoché : les agents
//     n'envoient ni chemins, ni adresses, ni lignes ; la page le dit.

const (
	// periodeDirectTW : clé de la période « En direct ».
	periodeDirectTW = "direct"
	// fenetreRangsTW : secondes cumulées dans les classements.
	fenetreRangsTW = 10
	// histoDirectTW : historique envoyé à l'ouverture (la page garde 60 s).
	histoDirectTW = 60 * time.Second
	// lignesDebutTW : lignes du défilé envoyées à l'ouverture.
	lignesDebutTW = 100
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
}

func (c *Console) vueDirectTW(q *req, d *donneesTW, v url.Values) {
	ms, _ := c.machines(q.r.Context())
	suivies, anciens, trop := selectionDirectTW(ms, d.Sources, d.Machine)
	x := &donneesDirectTW{Anciens: anciens, Trop: trop, DureeMax: int(dureeMaxDirect / time.Second),
		Reste:      texteSecondesBP(int(dureeMaxDirect / time.Second)),
		GeoIP:      c.opt.GeoIP != nil && lireInterface(q.r.Context(), c.db).GeoIP,
		Classes:    d.Classes,
		FiltreSite: d.Site != "" || d.Serveur != "", LienHistorique: lienTW(v, "periode", "15min")}
	for _, s := range suivies {
		x.Machines = append(x.Machines, s.nom)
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
	Nom  string `json:"nom"`
	N    int    `json:"n"`
	Pays string `json:"pays,omitempty"` // clients : drapeau (GeoIP du serveur)
	Q4   bool   `json:"q4,omitempty"`   // clients : rien que des 4xx (balayage ?)
}

// rangsTW : classements des 10 dernières secondes.
type rangsTW struct {
	Chemins   []rangTW `json:"chemins"`
	Clients   []rangTW `json:"clients"`
	Logiciels []rangTW `json:"logiciels"`
	Methodes  []rangTW `json:"methodes"`
	Codes     []rangTW `json:"codes"`
}

// siteFluxTW : un site pendant la seconde.
type siteFluxTW struct {
	Site    string `json:"site"`
	Serveur string `json:"serveur"`
	Machine string `json:"machine"`
	N       int    `json:"n"`
	E5      int    `json:"e5"`
}

// ligneFluxTW : une ligne du défilé.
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
	Pays     string  `json:"p,omitempty"`
	Logiciel string  `json:"l,omitempty"`
}

// pointTW : le message d'une seconde.
type pointTW struct {
	T     int64                           `json:"t"`
	N     int                             `json:"n"` // requêtes
	C     [protocole.DirectWebClasses]int `json:"c"` // 2xx, 3xx, 4xx, 5xx, autre, tcp
	P50   float64                         `json:"p50"`
	P95   float64                         `json:"p95"` // -1 : durée inconnue
	Env   int64                           `json:"env"` // octets envoyés
	Sites []siteFluxTW                    `json:"sites,omitempty"`
	Rangs *rangsTW                        `json:"rangs,omitempty"`
	Lgn   []ligneFluxTW                   `json:"lignes,omitempty"`
	Ech   bool                            `json:"ech,omitempty"` // défilé : échantillon (trop de lignes)
	SansD bool                            `json:"sd,omitempty"`  // un agent n'envoie pas le détail
	SansA bool                            `json:"sa,omitempty"`  // un agent ne garde pas les adresses
	seaux [protocole.DirectWebNbSeaux]int `json:"-"`
	sites map[[3]string]*siteFluxTW       `json:"-"`
	rangs [5][]protocole.DirectCompte     `json:"-"`
}

// filtreFluxTW : filtres Serveur et Site de la page (vides : tous).
type filtreFluxTW struct{ serveur, site string }

// cumulTW : ce qui est additionné d'une seconde à l'autre.
type cumulTW struct {
	f      filtreFluxTW
	pays   func(string) string // client → drapeau ("" : inconnu, ou GeoIP coupée)
	fen    [][5][]protocole.DirectCompte
	paysDe map[string]string
}

// ajouter : un relevé web d'une machine dans le message de la seconde.
func (k *cumulTW) ajouter(p *pointTW, machine string, w *protocole.DirectWeb) {
	if w == nil {
		return
	}
	if p.sites == nil {
		p.sites = map[[3]string]*siteFluxTW{}
	}
	p.SansD = p.SansD || w.SansDetail
	p.SansA = p.SansA || w.SansAdresses
	sitesGardes := map[string]bool{}
	for _, s := range w.Sites {
		if (k.f.serveur != "" && s.Serveur != k.f.serveur) || (k.f.site != "" && s.Site != k.f.site) {
			continue
		}
		sitesGardes[s.Site] = true
		cle := [3]string{s.Site, s.Serveur, machine}
		x := p.sites[cle]
		if x == nil {
			x = &siteFluxTW{Site: s.Site, Serveur: s.Serveur, Machine: machine}
			p.sites[cle] = x
		}
		for i, n := range s.Classes {
			p.C[i] += n
			p.N += n
			x.N += n
		}
		x.E5 += s.Classes[3]
		for i, n := range s.Seaux {
			p.seaux[i] += n
		}
		p.Env += s.Envoye
	}
	// Classements : toute la machine (l'agent ne les range pas par site).
	for i, l := range [][]protocole.DirectCompte{w.Chemins, w.Clients, w.Logiciels, w.Methodes, w.Codes} {
		p.rangs[i] = append(p.rangs[i], l...)
	}
	if len(w.Lignes) < w.Vues && !w.SansDetail {
		p.Ech = true
	}
	for _, l := range w.Lignes {
		if (k.f.site != "" || k.f.serveur != "") && !sitesGardes[l.Site] {
			continue
		}
		p.Lgn = append(p.Lgn, ligneFluxTW{T: l.T, Machine: machine, Site: l.Site, Methode: l.Methode, Chemin: l.Chemin,
			Code: l.Code, Duree: l.Duree, Octets: l.Octets, Client: l.Client, Pays: k.drapeau(l.Client), Logiciel: l.Logiciel})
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

// adresseClientTW : adresse à chercher dans la GeoIP (« 192.0.2.x » →
// 192.0.2.0 ; « 2001:db8:1::/48 » → 2001:db8:1::).
func adresseClientTW(client string) (netip.Addr, bool) {
	if strings.HasSuffix(client, ".x") {
		client = strings.TrimSuffix(client, "x") + "0"
	}
	if p, err := netip.ParsePrefix(client); err == nil {
		return p.Addr(), true
	}
	a, err := netip.ParseAddr(client)
	return a, err == nil
}

// finir : quantiles, sites triés, classements des 10 dernières secondes.
func (k *cumulTW) finir(p *pointTW, avecRangs bool) {
	p.P50, p.P95 = quantilesTW(p.seaux)
	for _, s := range p.sites {
		p.Sites = append(p.Sites, *s)
	}
	sort.Slice(p.Sites, func(i, j int) bool {
		a, b := p.Sites[i], p.Sites[j]
		if a.N != b.N {
			return a.N > b.N
		}
		return a.Site+a.Serveur+a.Machine < b.Site+b.Serveur+b.Machine
	})
	if len(p.Sites) > sitesFluxTW {
		p.Sites = p.Sites[:sitesFluxTW]
	}
	sort.SliceStable(p.Lgn, func(i, j int) bool { return p.Lgn[i].T < p.Lgn[j].T })
	k.fen = append(k.fen, p.rangs)
	if len(k.fen) > fenetreRangsTW {
		k.fen = k.fen[len(k.fen)-fenetreRangsTW:]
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
		somme := map[string][2]int{}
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
		sort.Slice(out, func(a, b int) bool {
			if out[a].N != out[b].N {
				return out[a].N > out[b].N
			}
			return out[a].Nom < out[b].Nom
		})
		if len(out) > protocole.DirectWebListe {
			out = out[:protocole.DirectWebListe]
		}
		if i == 1 {
			for j := range out {
				out[j].Pays = k.drapeau(out[j].Nom)
			}
		}
		*l = out
	}
	return &r
}

// quantilesTW : médiane et p95 d'après les seaux de la seconde ; -1 :
// aucune durée connue.
func quantilesTW(s [protocole.DirectWebNbSeaux]int) (float64, float64) {
	cumul := map[float64]float64{}
	n := 0
	for i, x := range s {
		n += x
		le := math.Inf(1)
		if i < len(protocole.DirectWebBornes) {
			le = protocole.DirectWebBornes[i]
		}
		cumul[le] = float64(n)
	}
	if n == 0 {
		return -1, -1
	}
	arrondi := func(v float64) float64 {
		if math.IsNaN(v) {
			return -1
		}
		return math.Round(v*10000) / 10000
	}
	return arrondi(quantileSeaux(0.5, cumul)), arrondi(quantileSeaux(0.95, cumul))
}

// histoTW : les relevés déjà en mémoire, regroupés par seconde (heure du
// serveur), pour remplir la courbe, les classements et le défilé dès
// l'ouverture.
func histoTW(k *cumulTW, h *direct.Hub, l []suivieTW, dernier []int64, maintenant time.Time) (pts []pointTW, lignes []ligneFluxTW) {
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
		lignes = append(lignes, p.Lgn...)
		p.Lgn = nil
		pts = append(pts, p)
	}
	if len(lignes) > lignesDebutTW {
		lignes = lignes[len(lignes)-lignesDebutTW:]
	}
	return pts, lignes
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
		a, ok := adresseClientTW(client)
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
	a, ok := c.opt.Direct.AbonnerWeb(ids)
	if !ok {
		http.Error(q.w, "trop de pages en direct", http.StatusTooManyRequests)
		return
	}
	defer c.opt.Direct.Desabonner(a)
	k := &cumulTW{f: filtreFluxTW{serveur: filtreTW(v, "serveur"), site: filtreTW(v, "site")}, pays: c.paysTW(ctx)}

	h := q.w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // nginx : pas de mise en tampon
	rc := http.NewResponseController(q.w)
	ecrire := func(s string) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(delaiEcritFlux))
		if _, err := io.WriteString(q.w, s); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	envoyer := func(evenement string, v any) bool {
		b, _ := json.Marshal(v)
		return ecrire("event: " + evenement + "\ndata: " + string(b) + "\n\n")
	}
	q.w.WriteHeader(http.StatusOK)
	maintenant := c.maintenant()
	dernier := make([]int64, len(l))
	pts, lignes := histoTW(k, c.opt.Direct, l, dernier, maintenant)
	debut := struct {
		Machines []string      `json:"machines"`
		Max      int           `json:"max"`
		T        int64         `json:"t"`
		Histo    []pointTW     `json:"histo,omitempty"`
		Lignes   []ligneFluxTW `json:"lignes,omitempty"`
		Rangs    *rangsTW      `json:"rangs,omitempty"`
	}{Max: int(dureeMaxDirect / time.Second), T: maintenant.UnixMilli(), Histo: pts, Lignes: lignes}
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

// postDetailTW : réglages « Chemins, adresses et défilé » et « Adresses des
// clients » (administrateur) ; envoyés aux agents avec leur configuration.
func (c *Console) postDetailTW(q *req) {
	detail := q.r.PostFormValue("detail") == "1"
	adresses := q.r.PostFormValue("adresses")
	err := c.ecrireReglagesTW(q, func(r *traficweb.Reglages) error {
		r.SansDetail = !detail
		r.Adresses = adresses
		return nil
	})
	c.retour(q, retourTW(q), err, q.T("réglages du détail enregistrés ; les agents les appliquent en quelques secondes"))
}
