// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/durees"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/direct"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/traficweb"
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

// puceRQ : un filtre actif, avec le lien qui le retire, et celui qui
// l'inverse (« seulement » ou « tout sauf », SPEC § 602 ; vide : sans objet).
type puceRQ struct {
	Nom, Valeur, Retirer, Inverser string
	Sauf                           bool
}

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
	// Pays (SPEC § 219.17) : filtre du serveur, si la base GeoIP est là.
	GeoIP bool
	Pays  string
	// LienAlerte : « Créer une alerte » (administrateurs) ; Partielle : des
	// filtres ne sont pas dans les métriques (la règle ne les garde pas).
	LienAlerte string
	Partielle  bool
	// Bloquer : carte « Bloquer cette adresse » (client entier filtré).
	Bloquer *bloquerRQ
	// Erreurs 5xx gardées 24 h (SPEC § 219.17) : réglage coché ; vue
	// choisie ; lignes (500 au plus) et 5xx non gardées.
	Erreurs24h          bool
	Vue24h              bool
	LienDirect, Lien24h string
	Erreurs             []ligneErreurRQ
	Perdues             int
	ErreursMax          bool // 500 lignes montrées : il y en a peut-être d'autres
	// SPEC § 602 : champs cachés du formulaire (« sauf », « qui »), raccourcis
	// (sans les robots, sans mon adresse), et recherches enregistrées.
	Caches      [][2]string
	Raccourcis  []lienFlux
	Requete     string
	Filtree     bool // filtre ou pays : toutes les requêtes ne passent pas
	Recherches  []raccourciLogs
	AvecOrigine bool // au moins une ligne dit qui a répondu (vue « 24 h »)
}

// ligneErreurRQ : une 5xx gardée, prête pour la page.
type ligneErreurRQ struct {
	Heure, Machine, Site, Methode, Chemin, Duree, Taille, Client, Pays, PaysCode, Logiciel  string
	Code                                                                                    int
	LienMachine, LienSite, LienMethode, LienChemin, LienCode, LienClient, LienPays, LienLog string
	Reponse, LienQui, App                                                                   string // SPEC § 599
	T                                                                                       int64
	Secondes, SecondesApp                                                                   float64
	Origine                                                                                 int
	SiteBrut                                                                                string
	Lente                                                                                   bool
}

// maxErreursRQ : lignes montrées au plus dans la vue « Erreurs 5xx (24 h) ».
const maxErreursRQ = 500

// bloquerRQ : commandes à copier (jamais lancées par mirador, SPEC § 136)
// et ajout à la liste de blocage.
type bloquerRQ struct {
	IP                 string
	Nft, NftPrep, NftR string // commande, préparation (une fois), retrait
	Ipt, IptR          string
	Liste              bool   // liste de blocage publiée : bouton « Ajouter »
	Deja               bool   // déjà ajoutée à la main
	Protegee           string // raison pour laquelle elle ne sera jamais bloquée
	Retour             string // page à rouvrir après l'ajout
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
	pays := c.paysTW(ctx)
	r.GeoIP = pays != nil
	reg, err := traficweb.Lire(ctx, c.db)
	r.Erreurs24h = err == nil && reg.Erreurs24h && !reg.SansDetail
	e := lireEtatRQ(v)
	e.machine = r.Machine
	if !r.GeoIP {
		e.pays, e.saufPays = "", ""
	}
	e.vue24h = e.vue24h && r.Erreurs24h
	r.Pays, r.Vue24h = e.pays, e.vue24h
	r.Onglet = ongletsTW{Actif: "requetes", LienTrafic: "/web-traffic?periode=direct", LienRequetes: e.lien("", ""),
		LienSources: "/web-traffic/sources", ACorriger: d.Resume.ACorriger}
	if r.Machine != "" {
		r.Onglet.LienTrafic += "&machine=" + url.QueryEscape(r.Machine)
		r.Onglet.LienSources += "?machine=" + url.QueryEscape(r.Machine)
	}
	f := r.Filtre
	r.Codes = append(r.Codes, lienFlux{q.T("Tous"), e.lien("codes", ""), f.Code == ""})
	for _, x := range protocole.CodesFiltre {
		nom := x
		if x == "err" {
			nom = q.T("Erreurs")
		}
		r.Codes = append(r.Codes, lienFlux{nom, e.lien("codes", x), f.Code == x})
	}
	if f.Code != "" && !slices.Contains(protocole.CodesFiltre, f.Code) { // code exact (clic sur un code)
		r.Codes = append(r.Codes, lienFlux{f.Code, e.lien("codes", f.Code), true})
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
	r.Puces = e.puces(q, r.Logiciels)
	r.Filtree = !f.Vide() || e.pays != "" || e.saufPays != ""
	r.preparerSauf(q, e, traficweb.ClientSelon(reg.Adresses, q.ip.Unmap().String()))
	if r.Recherches, err = c.recherchesWeb(ctx, q.u.ID); err != nil {
		c.journal.Error("recherches de la page Requêtes HTTP", "erreur", err)
	}
	if q.admin() && len(r.Puces) > 0 { // sans filtre : rien à surveiller de précis
		r.LienAlerte = "/rules/new?" + lienRegleRQ(e).Encode() + "#perso"
		r.Partielle = f.Methode != "" || f.Chemin != "" || f.Client != "" || f.Logiciel != "" || r.Pays != "" ||
			f.Qui != "" || e.sauf() || (f.Code != "" && f.Code != "err" && !strings.HasSuffix(f.Code, "xx"))
	}
	if a, err := netip.ParseAddr(f.Client); err == nil && !r.SansClient {
		r.Bloquer = c.bloquerRQ(q, a.Unmap(), e.lien("", ""))
	}
	r.LienVider = "/web-traffic/requests"
	if r.Erreurs24h {
		d, h := e, e
		d.vue24h, h.vue24h = false, true
		r.LienDirect, r.Lien24h = d.lien("", ""), h.lien("", "")
		if r.Vue24h {
			r.LienVider += "?vue=24h"
		}
	}
	// Machines suivies et flux.
	ms, _ := c.machines(ctx)
	suivies, anciens, trop := selectionDirectTW(ms, d.Sources, r.Machine)
	x := &donneesDirectTW{Anciens: anciens, Trop: trop, DureeMax: int(dureeMaxDirect / time.Second),
		Reste: durees.Precise(dureeMaxDirect)}
	for _, s := range suivies {
		x.Machines = append(x.Machines, s.nom)
	}
	if r.Vue24h {
		c.erreursRQ(q, &r, e, ms)
	} else if len(suivies) > 0 && c.opt.Direct != nil && !r.SansDetail {
		w := e.valeurs()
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
	texte string // filtre envoyé aux agents
	// partiel : trop long pour eux, il en manque une partie (SPEC § 602).
	partiel bool
	pays    string // code du pays (« FR ») ; "" : tous
	sauf    string // pays écartés (SPEC § 602)
	k       cumulTW
	// tampon : lignes de la seconde, réutilisées d'une seconde à l'autre
	// (retour du 19/12, SPEC § 246 : ~3 Mo alloués chaque seconde au pire
	// cas, toute la page ouverte). Le message est encodé avant la seconde
	// suivante : rien ne garde ces lignes.
	tampon []ligneFluxTW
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
		// Pays (SPEC § 219.17) : filtré ici seulement (l'agent n'a pas la
		// base GeoIP).
		d := x.k.drapeau(l.Client)
		if !paysVoulu(codeDrapeau(d), x.pays, x.sauf) {
			continue
		}
		n++
		s.Lignes = append(s.Lignes, ligneFluxTW{T: l.T, Machine: machine, Site: l.Site, Methode: l.Methode, Chemin: l.Chemin,
			Code: l.Code, Duree: l.Duree, Octets: l.Octets, Client: l.Client, Fiche: x.k.admin && ipPubliqueTexte(l.Client), Pays: d, Logiciel: l.Logiciel,
			Qui: l.Origine, App: l.DureeApp})
	}
	tousPays := x.pays == "" && x.sauf == ""
	parAgent := w.Requetes && w.Filtre == x.texte // filtre (sans le pays) appliqué par l'agent
	complet := tousPays && !x.partiel
	switch {
	case w.SansDetail:
		// Rien de détaillé : on ne sait pas combien passent le filtre.
		vide := x.f.Vide() && tousPays
		s.Approx = s.Approx || !vide
		if vide {
			s.N += w.Vues
		}
	case parAgent && complet:
		// Filtre appliqué par l'agent : compte exact.
		s.N += w.Retenues
		s.Ech = s.Ech || w.Retenues > len(w.Lignes)
	case parAgent && w.Retenues <= len(w.Lignes), !parAgent && len(w.Lignes) >= w.Vues:
		s.N += n // toutes les requêtes utiles sont là : compte exact
	default:
		// Échantillon (ancien agent, filtre d'une autre page, pays sur
		// un trafic chargé) : estimation d'après la part qui passe.
		s.Approx, s.Ech = true, true
		base := w.Vues
		if parAgent {
			base = w.Retenues
		}
		if len(w.Lignes) > 0 {
			s.N += int(math.Round(float64(n) * float64(base) / float64(len(w.Lignes))))
		}
	}
}

// codeDrapeau : code du pays (« FR ») d'un drapeau ; "" sinon.
func codeDrapeau(d string) string {
	r := []rune(d)
	if len(r) != 2 || r[0] < 0x1F1E6 || r[0] > 0x1F1FF || r[1] < 0x1F1E6 || r[1] > 0x1F1FF {
		return ""
	}
	return string([]rune{r[0] - 0x1F1E6 + 'A', r[1] - 0x1F1E6 + 'A'})
}

// lirePaysRQ : filtre Pays de l'adresse (deux lettres) ; "" sinon.
func lirePaysRQ(v url.Values) string {
	p := strings.ToUpper(strings.TrimSpace(v.Get("pays")))
	if drapeau(p) == "" {
		return ""
	}
	return p
}

// finir : lignes dans l'ordre, bornées.
func (x *lecteurRQ) finir(s *secondeRQ) {
	slices.SortStableFunc(s.Lignes, func(a, b ligneFluxTW) int { return cmp.Compare(a.T, b.T) })
	if len(s.Lignes) > lignesMsgRQ {
		s.Lignes, s.Ech = espacerRQ(s.Lignes, lignesMsgRQ), true
	}
}

// espacerRQ : n lignes prises à intervalles réguliers (l'ordre est gardé),
// rangées en place au début de l (sans allocation) : la ligne prise pour
// la place i vient de l'indice i*len/n, jamais avant i, donc pas encore
// écrasée.
func espacerRQ(l []ligneFluxTW, n int) []ligneFluxTW {
	t := len(l)
	for i := 0; i < n; i++ {
		l[i] = l[i*t/n]
	}
	return l[:n]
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
	x := &lecteurRQ{f: protocole.LireFiltreDirect(v), k: cumulTW{pays: c.paysTW(ctx), admin: q.admin()}}
	if x.k.pays != nil {
		e := lireEtatRQ(v)
		x.pays, x.sauf = e.pays, e.saufPays
	}
	entier := false
	x.texte, entier = x.f.PourAgents()
	x.partiel = !entier
	liberer, ok := placeFlux(q, c.placesDirect)
	if !ok {
		return
	}
	defer liberer()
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
	s.Lignes = x.tampon[:0]
	defer func() { x.tampon = s.Lignes[:0] }()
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
	// Message encodé dans un tampon gardé d'un envoi à l'autre et écrit
	// tel quel (SPEC § 246 : avant, deux copies de plus par message, plus
	// de 100 Ko chaque seconde pour la page Requêtes).
	var tampon bytes.Buffer
	enc := json.NewEncoder(&tampon)
	envoyer = func(evenement string, v any) bool {
		tampon.Reset()
		tampon.WriteString("event: " + evenement + "\ndata: ")
		if err := enc.Encode(v); err != nil { // Encode finit par « \n »
			return false
		}
		tampon.WriteString("\n")
		_ = rc.SetWriteDeadline(time.Now().Add(delaiEcritFlux))
		if _, err := q.w.Write(tampon.Bytes()); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	q.w.WriteHeader(http.StatusOK)
	return ecrire, envoyer
}

// liensAlerteWeb : pages du trafic web déjà filtrées pour une alerte du
// groupe « web » (SPEC § 219.17) : de l'alerte à la cause en un clic.
func liensAlerteWeb(q *req, regle string, e labels.Labels) [][2]string {
	v := url.Values{}
	if m := e.Get("instance"); m != "" {
		v.Set("machine", m)
	}
	if s := e.Get("site"); s != "" && s != "-" && s != "autres" {
		v.Set("site", s)
	}
	lien := func(chemin string, plus ...string) string {
		w := url.Values{}
		for k, x := range v {
			w[k] = x
		}
		for i := 0; i+1 < len(plus); i += 2 {
			w.Set(plus[i], plus[i+1])
		}
		if len(w) == 0 {
			return chemin
		}
		return chemin + "?" + w.Encode()
	}
	switch regle {
	case "TraficWebErreurs":
		return [][2]string{{q.T("Voir les requêtes en erreur (5xx)"), lien("/web-traffic/requests", "codes", "5xx")},
			{q.T("Trafic du site"), lien("/web-traffic", "periode", "1h")}}
	case "TraficWebLent":
		return [][2]string{{q.T("Voir les requêtes lentes"), lien("/web-traffic/requests", "lent", "800")},
			{q.T("Trafic du site"), lien("/web-traffic", "periode", "1h")}}
	case "TraficWebSilence":
		return [][2]string{{q.T("Trafic du site"), lien("/web-traffic", "periode", "24h")}, {q.T("Sources"), "/web-traffic/sources?machine=" + url.QueryEscape(v.Get("machine"))}}
	case "TraficWebScan", "AttaquesWeb":
		a := e.Get("adresse")
		if a == "" || a == "-" {
			return [][2]string{{q.T("Voir les requêtes en erreur (4xx)"), lien("/web-traffic/requests", "codes", "4xx")}}
		}
		return [][2]string{{q.T("Voir les requêtes de cette adresse"), lien("/web-traffic/requests", "client", a)}}
	case "JournalAccesIllisible":
		return [][2]string{{q.T("Voir les sources"), "/web-traffic/sources?machine=" + url.QueryEscape(v.Get("machine"))}}
	}
	return nil
}

// --- Bloquer une adresse (SPEC § 219.17) -------------------------------------------

// tableNftRQ : table nftables à part (celle du script mirador-blocage n'est
// pas touchée).
const tableNftRQ = "inet mirador_manuel"

// bloquerRQ : commandes nftables et iptables pour une adresse entière, à
// lancer par l'utilisateur sur la machine du site ; mirador ne les lance
// jamais (SPEC § 136).
func (c *Console) bloquerRQ(q *req, a netip.Addr, retour string) *bloquerRQ {
	// netip vérifie l'adresse, mais garde n'importe quel texte comme zone
	// IPv6 (« %eth0 »). Un caractère hors de cette liste (espace, « $ »,
	// apostrophe…) agirait dans le shell : pas de carte.
	const zoneSure = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._+=@-"
	if strings.Trim(a.Zone(), zoneSure) != "" {
		return nil
	}
	ip := a.String()
	b := &bloquerRQ{IP: ip, Retour: retour}
	set, ipt := "v4", "iptables"
	if a.Is6() {
		set, ipt = "v6", "ip6tables"
	}
	b.NftPrep = "sudo nft add table " + tableNftRQ + "\n" +
		"sudo nft add set " + tableNftRQ + " v4 '{ type ipv4_addr; flags timeout; }'\n" +
		"sudo nft add set " + tableNftRQ + " v6 '{ type ipv6_addr; flags timeout; }'\n" +
		"sudo nft add chain " + tableNftRQ + " entree '{ type filter hook input priority -10; policy accept; }'\n" +
		"sudo nft add chain " + tableNftRQ + " transit '{ type filter hook forward priority -10; policy accept; }'\n" +
		"sudo nft add rule " + tableNftRQ + " entree ip saddr @v4 drop\n" +
		"sudo nft add rule " + tableNftRQ + " entree ip6 saddr @v6 drop\n" +
		"sudo nft add rule " + tableNftRQ + " transit ip saddr @v4 drop\n" +
		"sudo nft add rule " + tableNftRQ + " transit ip6 saddr @v6 drop"
	b.Nft = "sudo nft add element " + tableNftRQ + " " + set + " '{ " + ip + " timeout 7d }'"
	b.NftR = "sudo nft delete element " + tableNftRQ + " " + set + " '{ " + ip + " }'"
	b.Ipt = "sudo " + ipt + " -I INPUT -s " + ip + " -j DROP\n" +
		"sudo " + ipt + " -I DOCKER-USER -s " + ip + " -j DROP   # " + q.T("seulement si Docker est installé")
	b.IptR = "sudo " + ipt + " -D INPUT -s " + ip + " -j DROP\n" +
		"sudo " + ipt + " -D DOCKER-USER -s " + ip + " -j DROP"
	r := c.lireBlocage(q.r.Context())
	b.Liste = r.Actif
	for _, x := range r.Ajouts {
		if x.IP == ip && x.Jusqu > q.t.Unix() {
			b.Deja = true
		}
	}
	if b.Liste && q.admin() {
		if _, err := c.adresseAjoutable(q, r, ip); err != nil {
			b.Protegee = q.T(err.Error())
		}
	}
	return b
}

// --- Créer une alerte depuis le filtre (SPEC § 219.17) -----------------------------

// lienRegleRQ : paramètres de « Nouvelle règle » (machine, site, codes,
// lenteur : ce que les métriques connaissent).
func lienRegleRQ(e etatRQ) url.Values {
	v := url.Values{"depuis": {"requetes"}}
	for _, x := range [][2]string{{"machine", e.machine}, {"site", e.f.Site}, {"codes", e.f.Code}} {
		if x[1] != "" {
			v.Set(x[0], x[1])
		}
	}
	if e.f.LentMs > 0 {
		v.Set("lent", strconv.Itoa(e.f.LentMs))
	}
	return v
}

// regleDepuisRQ : règle préparée d'après le filtre (rien n'est enregistré :
// le formulaire complet s'ouvre pré-rempli). Lenteur : 95 % des requêtes
// sous le seuil ; sinon nombre de requêtes par minute (codes de la famille,
// « err » : 4xx et 5xx, code exact : sa famille).
func regleDepuisRQ(v url.Values) alertes.Regle {
	f := protocole.LireFiltreDirect(v)
	machine := filtreTW(v, "machine")
	sel := []string{}
	if machine != "" {
		sel = append(sel, `instance="`+echapperPromQL(machine)+`"`)
	}
	if f.Site != "" {
		sel = append(sel, `site="`+echapperPromQL(f.Site)+`"`)
	}
	r := alertes.Regle{Groupe: "web", Gravite: alertes.Avertissement, Active: true, Origine: "interface",
		Intervalle: alertes.Duree(time.Minute), Pour: alertes.Duree(5 * time.Minute)}
	quoi := "Requetes"
	if f.LentMs > 0 {
		quoi = "Lent"
		r.Expr = fmt.Sprintf(`histogram_quantile(0.95, sum by (instance, site, serveur, le) (rate(mirador_web_duree_secondes_bucket{%s}[10m]))) > %g`,
			strings.Join(sel, ","), float64(f.LentMs)/1000)
		r.Pour = alertes.Duree(10 * time.Minute)
		r.Resume = "Le site {{ $labels.site }} ({{ $labels.instance }}) répond lentement : 95 % des requêtes en moins de {{ $value | humanizeDuration }}"
		r.Description = fmt.Sprintf("Préparée depuis Trafic web › Requêtes HTTP : 95 %% des requêtes en plus de %d ms pendant 10 min.", f.LentMs)
	} else {
		classe, seuil := "", 600.0
		switch c := f.Code; {
		case c == "err":
			classe, quoi, seuil = `classe=~"4xx|5xx"`, "Erreurs", 30
		case strings.HasSuffix(c, "xx"):
			classe, quoi, seuil = `classe="`+c+`"`, "Codes"+c, 30
		case c != "":
			classe, quoi, seuil = `classe="`+c[:1]+`xx"`, "Codes"+c[:1]+"xx", 30
		}
		if classe != "" {
			sel = append(sel, classe)
		}
		r.Expr = fmt.Sprintf(`sum by (instance, site, serveur) (rate(mirador_web_requetes_total{%s}[5m])) * 60 > %g`, strings.Join(sel, ","), seuil)
		r.Resume = "Le site {{ $labels.site }} ({{ $labels.instance }}) : {{ $value | humanize }} requêtes par minute"
		if f.Code != "" {
			r.Resume += " (" + f.Code + ")"
		}
		r.Description = "Préparée depuis Trafic web › Requêtes HTTP : nombre de requêtes par minute (moyenne sur 5 min) au-dessus du seuil. Régler le seuil d'après la page Trafic."
	}
	r.Nom = "Web" + quoi + nomRegleDe(f.Site)
	if len(r.Nom) > 64 {
		r.Nom = r.Nom[:64]
	}
	return r
}

// --- Erreurs 5xx gardées 24 h (SPEC § 219.17) ---------------------------------------

// erreursRQ : la vue « Erreurs 5xx (24 h) » : lignes gardées qui passent
// le filtre, la plus récente d'abord, 500 au plus.
func (c *Console) erreursRQ(q *req, r *donneesRequetesTW, e etatRQ, ms []flotte.InfoMachine) {
	// Périmètre du compte (SPEC § 176) : seulement ses machines.
	var id int64
	permises := make(map[string]bool, len(ms))
	for _, m := range ms {
		permises[m.Nom] = true
		if m.Nom == r.Machine {
			id = m.ID
		}
	}
	if r.Machine != "" && id == 0 {
		return
	}
	k := cumulTW{pays: c.paysTW(q.r.Context())}
	garde := func(l *traficweb.LigneErreur) bool {
		if !e.f.Accepte(&l.DirectLigne) {
			return false
		}
		return e.pays == "" && e.saufPays == "" || paysVoulu(codeDrapeau(k.drapeau(l.Client)), e.pays, e.saufPays)
	}
	ls, perdues, err := traficweb.ListerErreurs(q.r.Context(), c.db, id, e.f.Site, q.t, maxErreursRQ,
		func(nom string) bool { return permises[nom] }, garde)
	if err != nil {
		r.Erreur = q.T("erreurs 5xx illisibles")
		return
	}
	r.Perdues, r.ErreursMax = perdues, len(ls) >= maxErreursRQ
	for _, l := range ls {
		x := ligneErreurRQ{Heure: time.UnixMilli(l.T).In(fuseau.Load()).Format("02/01 15:04:05"), Machine: l.Machine, Site: l.Site,
			Methode: l.Methode, Chemin: l.Chemin, Code: l.Code, Client: l.Client, Logiciel: l.Logiciel, Lente: l.Duree >= 1, T: l.T, Secondes: l.Duree,
			SecondesApp: l.DureeApp, Origine: l.Origine, SiteBrut: l.Site}
		if l.Origine > 0 && l.Origine < protocole.NbOrigines {
			r.AvecOrigine = true
			x.Reponse, x.LienQui = q.T(nomsQuiRQ[l.Origine]), e.lien("qui", protocole.NomsOrigines[l.Origine])
		}
		if l.DureeApp > 0 {
			x.App = q.Tf("dont application : %s", dureeRQ(q, l.DureeApp))
		}
		x.Duree = dureeRQ(q, l.Duree)
		x.Taille = "—"
		if l.Octets >= 0 {
			x.Taille = q.V(tailleLisible(l.Octets))
		}
		x.LienMachine, x.LienSite, x.LienCode = e.lien("machine", l.Machine), e.lien("site", l.Site), e.lien("codes", strconv.Itoa(l.Code))
		if l.Methode != "" {
			x.LienMethode = e.lien("methode", l.Methode)
		}
		if l.Chemin != "" {
			x.LienChemin = e.lien("chemin", l.Chemin)
		}
		if l.Client != "" {
			x.LienClient = e.lien("client", l.Client)
			if x.Pays = k.drapeau(l.Client); x.Pays != "" {
				x.PaysCode = codeDrapeau(x.Pays)
				x.LienPays = e.lien("pays", x.PaysCode)
			}
		}
		if l.Logiciel != "" && l.Logiciel != "-" {
			x.LienLog = e.lien("logiciel", l.Logiciel)
		}
		r.Erreurs = append(r.Erreurs, x)
	}
}
