// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/direct"
)

// Trafic web › Requêtes (SPEC § 219.16, demande du 14/12 : « une page où
// l'on voit toutes les requêtes en temps réel avec filtre si besoin »).
//
//   - Filtres dans l'adresse : machine, site, codes (famille, « err » ou
//     code exact), méthode, chemin (contient), client (adresse ou début),
//     logiciel (navigateurs, robots, outils ou une famille), plus lent que
//     (ms). Le filtre part aux agents (en-tête du direct) : ils envoient
//     toutes les requêtes qui le passent, 200 par seconde et par machine au
//     plus (échantillon au-delà). Le serveur refiltre toujours (ancien
//     agent, deux pages aux filtres différents).
//   - Un seul flux pour la page (GET /web-traffic/requests/live), mêmes
//     garde-fous que le direct : session revérifiée, coupure à 15 min,
//     arrêt 30 s après la fermeture, rien n'écrit dans la base.
//   - Le navigateur garde les 1 000 dernières lignes (pause, vider, export
//     CSV des lignes montrées) ; tout est posé avec textContent.

const (
	// lignesMsgRQ : lignes par message au plus (20 machines × 200 lignes :
	// trop pour un navigateur) ; au-delà, une sur deux, une sur trois…
	lignesMsgRQ = 400
	// lignesDebutRQ : lignes envoyées à l'ouverture (les 10 dernières
	// secondes gardées avec leur détail).
	lignesDebutRQ = 400
)

// methodesRQ : méthodes proposées dans le filtre.
var methodesRQ = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "PROPFIND"}

// pucesRQ : un filtre actif, avec le lien qui le retire.
type puceRQ struct{ Nom, Valeur, Retirer string }

// donneesRequetesTW : la page Requêtes.
type donneesRequetesTW struct {
	Desactive  bool
	Onglet     ongletsTW
	Erreur     string
	Machine    string
	Machines   []string
	Filtre     protocole.FiltreDirect
	Codes      []lienFlux
	Methodes   []string
	Logiciels  [][2]string // valeur, libellé
	Puces      []puceRQ
	LienVider  string
	SansDetail bool
	SansClient bool // réglage « Adresses des clients » : aucune
	Direct     *donneesDirectTW
}

// lienRQ : adresse de la page avec un filtre changé ("" : retiré).
func lienRQ(machine string, f protocole.FiltreDirect, cle, val string) string {
	v := f.Valeurs()
	if machine != "" {
		v.Set("machine", machine)
	}
	if val == "" {
		v.Del(cle)
	} else {
		v.Set(cle, val)
	}
	if len(v) == 0 {
		return "/web-traffic/requests"
	}
	return "/web-traffic/requests?" + v.Encode()
}

// pageRequetesTW : GET /web-traffic/requests.
func (c *Console) pageRequetesTW(q *req) {
	if !c.traficWebActif() {
		c.rendreCode(q, http.StatusNotFound, "trafic-web-requetes", "Trafic web", "trafic-web", donneesRequetesTW{Desactive: true})
		return
	}
	ctx := q.r.Context()
	v := q.r.URL.Query()
	d := donneesTW{Machine: filtreTW(v, "machine")}
	c.sourcesTW(ctx, q, &d)
	r := donneesRequetesTW{Machine: d.Machine, Machines: d.Machines, Filtre: protocole.LireFiltreDirect(v),
		SansDetail: d.SansDetail, SansClient: d.Adresses == "aucune", Erreur: d.Erreur}
	if r.Machine != "" && !slices.Contains(d.Machines, r.Machine) {
		r.Machine = ""
	}
	r.Onglet = ongletsTW{Actif: "requetes", LienTrafic: "/web-traffic?periode=direct", LienRequetes: lienRQ(r.Machine, r.Filtre, "", ""),
		LienSources: "/web-traffic/sources", ACorriger: d.Resume.ACorriger}
	if r.Machine != "" {
		r.Onglet.LienTrafic += "&machine=" + url.QueryEscape(r.Machine)
		r.Onglet.LienSources += "?machine=" + url.QueryEscape(r.Machine)
	}
	f := r.Filtre
	r.Codes = append(r.Codes, lienFlux{q.T("Tous"), lienRQ(r.Machine, f, "codes", ""), f.Code == ""})
	for _, x := range protocole.CodesFiltre {
		nom := x
		if x == "err" {
			nom = q.T("Erreurs")
		}
		r.Codes = append(r.Codes, lienFlux{nom, lienRQ(r.Machine, f, "codes", x), f.Code == x})
	}
	if f.Code != "" && !slices.Contains(protocole.CodesFiltre, f.Code) { // code exact (clic sur un code)
		r.Codes = append(r.Codes, lienFlux{f.Code, lienRQ(r.Machine, f, "codes", f.Code), true})
	}
	r.Methodes = methodesRQ
	if f.Methode != "" && !slices.Contains(r.Methodes, f.Methode) {
		r.Methodes = append(slices.Clone(r.Methodes), f.Methode)
	}
	r.Logiciels = [][2]string{{protocole.LogicielsNavigateurs, q.T("navigateurs")}, {protocole.LogicielsRobots, q.T("robots")},
		{protocole.LogicielsOutils, q.T("outils (curl, scripts…)")}}
	if l := f.Logiciel; l != "" && l != protocole.LogicielsNavigateurs && l != protocole.LogicielsRobots && l != protocole.LogicielsOutils {
		r.Logiciels = append(r.Logiciels, [2]string{l, l})
	}
	// Puces : les filtres actifs, chacun avec son ✕.
	vals := f.Valeurs()
	if r.Machine != "" {
		r.Puces = append(r.Puces, puceRQ{q.T("machine"), r.Machine, lienRQ("", f, "", "")})
	}
	for _, x := range [][2]string{{"site", q.T("site")}, {"codes", q.T("codes")}, {"methode", q.T("méthode")}, {"chemin", q.T("chemin")},
		{"client", q.T("client")}, {"logiciel", q.T("logiciel")}, {"lent", q.T("plus lent que")}} {
		val := vals.Get(x[0])
		if val == "" {
			continue
		}
		switch x[0] {
		case "codes":
			if val == "err" {
				val = q.T("erreurs (4xx, 5xx)")
			}
		case "lent":
			val += " ms"
		case "logiciel":
			for _, l := range r.Logiciels {
				if l[0] == val {
					val = l[1]
				}
			}
		}
		r.Puces = append(r.Puces, puceRQ{x[1], val, lienRQ(r.Machine, f, x[0], "")})
	}
	r.LienVider = "/web-traffic/requests"
	// Machines suivies et flux.
	ms, _ := c.machines(ctx)
	suivies, anciens, trop := selectionDirectTW(ms, d.Sources, r.Machine)
	x := &donneesDirectTW{Anciens: anciens, Trop: trop, DureeMax: int(dureeMaxDirect / time.Second),
		Reste: texteSecondesBP(int(dureeMaxDirect / time.Second))}
	for _, s := range suivies {
		x.Machines = append(x.Machines, s.nom)
	}
	if len(suivies) > 0 && c.opt.Direct != nil && !r.SansDetail {
		w := f.Valeurs()
		if r.Machine != "" {
			w.Set("machine", r.Machine)
		}
		x.Flux = "/web-traffic/requests/live"
		if len(w) > 0 {
			x.Flux += "?" + w.Encode()
		}
	}
	r.Direct = x
	c.rendre(q, "trafic-web-requetes", "Trafic web", "trafic-web", r)
}

// --- Flux ----------------------------------------------------------------------------

// secondeRQ : le message d'une seconde.
type secondeRQ struct {
	T      int64         `json:"t"`
	Vues   int           `json:"vues"` // requêtes lues (toutes)
	N      int           `json:"n"`    // requêtes qui passent le filtre
	Approx bool          `json:"approx,omitempty"`
	Ech    bool          `json:"ech,omitempty"` // toutes ne sont pas montrées
	SansD  bool          `json:"sd,omitempty"`
	Lignes []ligneFluxTW `json:"lignes,omitempty"`
}

// lecteurRQ : ce qui sert d'une seconde à l'autre.
type lecteurRQ struct {
	f     protocole.FiltreDirect
	texte string // f.Texte()
	k     cumulTW
}

// ajouter : un relevé web d'une machine dans le message de la seconde.
func (x *lecteurRQ) ajouter(s *secondeRQ, machine string, w *protocole.DirectWeb) {
	if w == nil {
		return
	}
	s.Vues += w.Vues
	s.SansD = s.SansD || w.SansDetail
	n := 0
	for i := range w.Lignes {
		l := &w.Lignes[i]
		if !x.f.Accepte(l) {
			continue
		}
		n++
		s.Lignes = append(s.Lignes, ligneFluxTW{T: l.T, Machine: machine, Site: l.Site, Methode: l.Methode, Chemin: l.Chemin,
			Code: l.Code, Duree: l.Duree, Octets: l.Octets, Client: l.Client, Pays: x.k.drapeau(l.Client), Logiciel: l.Logiciel})
	}
	switch {
	case w.SansDetail:
		// Rien de détaillé : on ne sait pas combien passent le filtre.
		s.Approx = s.Approx || !x.f.Vide()
		if x.f.Vide() {
			s.N += w.Vues
		}
	case w.Requetes && w.Filtre == x.texte:
		// Filtre appliqué par l'agent : compte exact.
		s.N += w.Retenues
		s.Ech = s.Ech || w.Retenues > len(w.Lignes)
	case len(w.Lignes) >= w.Vues:
		s.N += n // toutes les requêtes sont là : compte exact
	default:
		// Échantillon (ancien agent, ou filtre d'une autre page) :
		// estimation d'après la part qui passe le filtre.
		s.Approx, s.Ech = true, true
		if len(w.Lignes) > 0 {
			s.N += int(math.Round(float64(n) * float64(w.Vues) / float64(len(w.Lignes))))
		}
	}
}

// finir : lignes dans l'ordre, bornées.
func (x *lecteurRQ) finir(s *secondeRQ) {
	sort.SliceStable(s.Lignes, func(i, j int) bool { return s.Lignes[i].T < s.Lignes[j].T })
	if len(s.Lignes) > lignesMsgRQ {
		s.Lignes, s.Ech = espacerRQ(s.Lignes, lignesMsgRQ), true
	}
}

// espacerRQ : n lignes prises à intervalles réguliers (l'ordre est gardé).
func espacerRQ(l []ligneFluxTW, n int) []ligneFluxTW {
	out := make([]ligneFluxTW, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, l[i*len(l)/n])
	}
	return out
}

// fluxRequetesTW : GET /web-traffic/requests/live. Les machines sont
// choisies ici (mêmes règles que la page), jamais données par la page.
func (c *Console) fluxRequetesTW(q *req) {
	if c.opt.Direct == nil || !c.traficWebActif() {
		http.Error(q.w, "introuvable", http.StatusNotFound)
		return
	}
	v := q.r.URL.Query()
	ctx := q.r.Context()
	d := donneesTW{Machine: filtreTW(v, "machine")}
	c.sourcesTW(ctx, q, &d)
	if d.SansDetail {
		http.Error(q.w, "détail coupé (réglage)", http.StatusConflict)
		return
	}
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
	x := &lecteurRQ{f: protocole.LireFiltreDirect(v), k: cumulTW{pays: c.paysTW(ctx)}}
	x.texte = x.f.Texte()
	a, ok := c.opt.Direct.AbonnerRequetes(ids, x.texte)
	if !ok {
		http.Error(q.w, "trop de pages en direct", http.StatusTooManyRequests)
		return
	}
	defer c.opt.Direct.Desabonner(a)

	ecrire, envoyer := ouvrirFluxTW(q)
	maintenant := c.maintenant()
	dernier := make([]int64, len(l))
	debut := struct {
		Machines []string      `json:"machines"`
		Max      int           `json:"max"`
		T        int64         `json:"t"`
		Lignes   []ligneFluxTW `json:"lignes,omitempty"`
	}{Max: int(dureeMaxDirect / time.Second), T: maintenant.UnixMilli()}
	// Les 10 dernières secondes (gardées avec leur détail par le hub).
	var avant secondeRQ
	for i, s := range l {
		debut.Machines = append(debut.Machines, s.nom)
		for _, p := range c.opt.Direct.WebDepuis(s.id, maintenant.Add(-histoDirectTW).UnixMilli()) {
			dernier[i] = max(dernier[i], p.T)
			x.ajouter(&avant, s.nom, p.Web)
		}
	}
	sort.SliceStable(avant.Lignes, func(i, j int) bool { return avant.Lignes[i].T < avant.Lignes[j].T })
	if n := len(avant.Lignes); n > lignesDebutRQ {
		avant.Lignes = avant.Lignes[n-lignesDebutRQ:]
	}
	debut.Lignes = avant.Lignes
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
		s, recu := secondeRQTW(x, c.opt.Direct, l, dernier, c.maintenant())
		if recu {
			silence = 0
			if !envoyer("point", s) {
				return
			}
			continue
		}
		if silence++; silence >= int(battementFlux/rythmeDirectTW) {
			silence = 0
			if !ecrire(": \n\n") {
				return
			}
		}
	}
}

// secondeRQTW : relevés neufs et frais des machines suivies (recu : au
// moins un).
func secondeRQTW(x *lecteurRQ, h *direct.Hub, l []suivieTW, dernier []int64, t time.Time) (s secondeRQ, recu bool) {
	s.T = t.UnixMilli()
	for i, m := range l {
		for _, p := range h.WebDepuis(m.id, dernier[i]) {
			dernier[i] = max(dernier[i], p.T)
			if t.UnixMilli()-p.T > fraisDirectBP.Milliseconds() {
				continue
			}
			recu = true
			x.ajouter(&s, m.nom, p.Web)
		}
	}
	x.finir(&s)
	return s, recu
}

// ouvrirFluxTW : en-têtes d'un flux d'événements (EventSource) ; ecrire
// pose un texte, envoyer un événement JSON (faux : la page est partie).
func ouvrirFluxTW(q *req) (ecrire func(string) bool, envoyer func(string, any) bool) {
	h := q.w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // nginx : pas de mise en tampon
	rc := http.NewResponseController(q.w)
	ecrire = func(s string) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(delaiEcritFlux))
		if _, err := io.WriteString(q.w, s); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	envoyer = func(evenement string, v any) bool {
		b, _ := json.Marshal(v)
		return ecrire("event: " + evenement + "\ndata: " + string(b) + "\n\n")
	}
	q.w.WriteHeader(http.StatusOK)
	return ecrire, envoyer
}
