// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/direct"
	"mirador-stack/internal/server/flotte"
)

// « ● En direct » sur la page Bande passante (maquette validée le 30/11) :
// les MACHINES seulement, une valeur par seconde.
//
//   - La page choisit les machines suivies : les 10 premières qui passent les
//     filtres (site, type, nom, « seulement les épinglées »), classées par
//     débit de la dernière minute (métriques déjà reçues), plus les
//     épinglées (10 au plus) : 20 machines au plus.
//   - Un seul flux pour la page (EventSource, GET /bandwidth/live?m=…) :
//     le serveur demande le direct « réseau seulement » à ces machines (une
//     seule place parmi les 50 pages en direct) et envoie chaque seconde un
//     petit message JSON (nom, reçu, envoyé en octets/s). La page garde les
//     60 dernières secondes et dessine.
//   - Garde-fous du direct des machines (SPEC § 97) : arrêt 30 s après la
//     fermeture ou le masquage de la page, coupure à 15 min, session
//     revérifiée toutes les 10 s. Rien n'est écrit dans la base.

const (
	// topDirectBP : machines suivies d'office (les plus gourmandes).
	topDirectBP = 10
	// epinglesMaxBP : épingles gardées dans l'adresse de la page.
	epinglesMaxBP = 10
	// fenetreDirectBP : historique envoyé à l'ouverture du flux (la page
	// garde 60 s).
	fenetreDirectBP = 60 * time.Second
	// fraisDirectBP : un relevé plus vieux n'est plus montré (agent arrêté).
	fraisDirectBP = 3 * time.Second
)

// rythmeDirectBP : un message par seconde (variable pour les tests).
var rythmeDirectBP = time.Second

// Débit de la dernière minute (classement de départ, et moyenne montrée pour
// un agent trop ancien pour le direct) : cartes physiques, comme la page.
// Fenêtre de 2 min : au moins deux points avec des relevés toutes les 30 s.
const (
	exprDirectBPRecu   = `topk(1500, sum by (instance) (rate(node_network_receive_bytes_total{` + interfacesPhysiques + `}[2m])))`
	exprDirectBPEnvoye = `topk(1500, sum by (instance) (rate(node_network_transmit_bytes_total{` + interfacesPhysiques + `}[2m])))`
)

// typesDirectBP : choix du filtre Type (valeur, libellé).
var typesDirectBP = [][2]string{{"vm", "VM"}, {"lxc", "LXC"}, {"physique", "physique"}, {"autre", "autre"}}

// typeBP : type d'une machine (vm, lxc, physique ; "" : inconnu = « autre »)
// et rôle si connu (« nœud Proxmox », « VM 101 sur pve1 », groupe).
type typeBP struct{ Type, Role string }

// entreeDirectBP : débits de la dernière minute et types, gardés
// dureeCacheAutoBP (la page puis son flux les lisent à la suite).
type entreeDirectBP struct {
	debits  map[string][2]float64 // machine → reçu, envoyé (octets/s)
	invites map[string]typeBP     // nom d'un invité Proxmox → VM / LXC
	noeuds  map[string]bool       // nœuds Proxmox (physiques)
	erreur  string
	expire  time.Time
}

// filtreDirectBP : filtres du direct, lus dans l'adresse de la page.
type filtreDirectBP struct {
	Site, Type, Nom string
	Seules          bool
	Epingles        []string
}

// lireFiltreDirectBP : valeurs vérifiées (site connu, type connu, nom
// borné, épingles : machines connues, 10 au plus, sans doublon).
func lireFiltreDirectBP(v url.Values, sites map[string]bool, fiches map[string]flotte.InfoMachine) filtreDirectBP {
	f := filtreDirectBP{Site: strings.TrimSpace(v.Get("site")), Type: v.Get("type"), Nom: strings.TrimSpace(v.Get("nom")), Seules: v.Get("seules") == "1"}
	if !sites[f.Site] {
		f.Site = ""
	}
	connu := false
	for _, t := range typesDirectBP {
		connu = connu || t[0] == f.Type
	}
	if !connu {
		f.Type = ""
	}
	if len(f.Nom) > 64 {
		f.Nom = couperUTF8(f.Nom, 64)
	}
	vus := map[string]bool{}
	for _, n := range strings.Split(v.Get("epingles"), ",") {
		n = strings.TrimSpace(n)
		if _, ok := fiches[n]; !ok || vus[n] || len(f.Epingles) >= epinglesMaxBP {
			continue
		}
		vus[n] = true
		f.Epingles = append(f.Epingles, n)
	}
	return f
}

// machineDirectBP : une machine proposée au direct.
type machineDirectBP struct {
	Nom          string
	ID           int64
	Site, Type   string // Type : vm, lxc, physique, "" (autre)
	Role         string
	Recu, Envoye float64 // octets/s, dernière minute
	Direct       bool    // l'agent sait faire le direct
	Mesure       bool    // débit de la dernière minute connu
	Epinglee     bool
	Top          bool // parmi les 10 premières (sinon : suivie car épinglée)
}

// candidatDirectBP : machine avec un agent (ou un collecteur), approuvée.
// Un équipement sans agent (SNMP, Telegraf) n'a pas de direct.
func candidatDirectBP(m flotte.InfoMachine) bool {
	return m.Statut == "approuvee" && (m.Type == "agent" || m.Type == "collecteur") && m.Version != ""
}

// infosDirectBP : débits de la dernière minute et types (cache 25 s).
func (c *Console) infosDirectBP(ctx context.Context, t time.Time) entreeDirectBP {
	c.cacheBP.mu.Lock()
	e := c.cacheBP.direct
	c.cacheBP.mu.Unlock()
	if e.debits != nil && t.Before(e.expire) {
		return e
	}
	e = entreeDirectBP{debits: map[string][2]float64{}, invites: map[string]typeBP{}, noeuds: map[string]bool{}}
	if c.lecteur == nil {
		e.erreur = "métriques indisponibles"
		return e
	}
	var erreurs []string
	lire := func(expr string) []alertes.Echantillon {
		ech, err := c.lecteur.Instant(ctx, expr, t)
		if err != nil {
			if !requeteAnnulee(ctx, err) {
				erreurs = append(erreurs, err.Error())
			}
			return nil
		}
		return ech
	}
	for i, expr := range []string{exprDirectBPRecu, exprDirectBPEnvoye} {
		for _, x := range lire(expr) {
			inst := x.Etiquettes.Get("instance")
			if inst == "" || !valeurBP(x.Valeur) {
				continue
			}
			v := e.debits[inst]
			v[i] = x.Valeur
			e.debits[inst] = v
		}
	}
	// Type : invités Proxmox (nom de l'invité = nom de la machine mirador,
	// agent dans la VM ou le conteneur) et nœuds (physiques).
	for _, x := range lire(sprintfBP(exprBPInvitesInfo, "1h")) {
		noeud, nom, id := x.Etiquettes.Get("instance"), x.Etiquettes.Get("nom"), x.Etiquettes.Get("id")
		if noeud != "" {
			e.noeuds[noeud] = true
		}
		if nom == "" {
			continue
		}
		tb := typeBP{Type: "vm", Role: "VM " + id}
		if x.Etiquettes.Get("type") == "lxc" {
			tb = typeBP{Type: "lxc", Role: "CT " + id}
		}
		if noeud != "" {
			tb.Role += " sur " + noeud
		}
		e.invites[nom] = tb
	}
	if len(erreurs) > 0 {
		e.erreur = "lecture des métriques incomplète : " + erreurs[0]
	}
	e.expire = t.Add(dureeCacheAutoBP)
	if len(erreurs) == 0 && ctx.Err() == nil {
		c.cacheBP.mu.Lock()
		c.cacheBP.direct = e
		c.cacheBP.mu.Unlock()
	}
	return e
}

// typeDe : type et rôle d'une machine. D'abord Proxmox (invité : VM ou LXC ;
// nœud : physique), sinon le type choisi sur la fiche (« vm », « vps »,
// « conteneur », « physique », « nas »…) ; sinon inconnu (« autre »).
func (e entreeDirectBP) typeDe(m flotte.InfoMachine) typeBP {
	if tb, ok := e.invites[m.Nom]; ok {
		return tb
	}
	if e.noeuds[m.Nom] {
		return typeBP{Type: "physique", Role: "nœud Proxmox"}
	}
	tb := typeBP{Role: m.Groupe}
	env := strings.ToLower(m.Env)
	switch {
	case strings.Contains(env, "lxc") || strings.Contains(env, "conteneur") || env == "ct":
		tb.Type = "lxc"
	case strings.Contains(env, "vm") || strings.Contains(env, "vps") || strings.Contains(env, "virtuel"):
		tb.Type = "vm"
	case strings.Contains(env, "physique") || strings.Contains(env, "nas") || strings.Contains(env, "serveur"):
		tb.Type = "physique"
	}
	return tb
}

// roleBPL : rôle écrit par le serveur (« nœud Proxmox », « VM 101 sur
// pve1 ») dans une langue ; un groupe (nom donné par l'utilisateur) reste tel quel.
func roleBPL(l i18n.Langue, r string) string {
	switch {
	case l == i18n.FR:
		return r
	case r == "nœud Proxmox":
		return i18n.T(l, r)
	case strings.HasPrefix(r, "VM ") || strings.HasPrefix(r, "CT "):
		return i18n.Message(l, r)
	}
	return r
}

// libelleTypeBP : « VM », « LXC », « physique », « autre ».
func libelleTypeBP(t string) string {
	for _, x := range typesDirectBP {
		if x[0] == t {
			return x[1]
		}
	}
	return "autre"
}

// selectionDirectBP : les machines suivies (10 premières qui passent les
// filtres, par débit de la dernière minute, plus les épinglées qui passent
// les filtres) ; 20 au plus, de la plus gourmande à la plus petite.
func selectionDirectBP(ms []flotte.InfoMachine, e entreeDirectBP, f filtreDirectBP) []machineDirectBP {
	epinglee := map[string]bool{}
	for _, n := range f.Epingles {
		epinglee[n] = true
	}
	nom := strings.ToLower(f.Nom)
	var l []machineDirectBP
	for _, m := range ms {
		if !candidatDirectBP(m) {
			continue
		}
		tb := e.typeDe(m)
		switch {
		case f.Site != "" && m.Site != f.Site,
			f.Type == "autre" && tb.Type != "",
			f.Type != "" && f.Type != "autre" && tb.Type != f.Type,
			nom != "" && !strings.Contains(strings.ToLower(m.Nom), nom),
			f.Seules && !epinglee[m.Nom]:
			continue
		}
		d, mesure := e.debits[m.Nom]
		l = append(l, machineDirectBP{Nom: m.Nom, ID: m.ID, Site: m.Site, Type: tb.Type, Role: tb.Role, Recu: d[0], Envoye: d[1],
			Direct: flotte.ACapacite(m.Capacites, protocole.CapaciteDirect), Mesure: mesure, Epinglee: epinglee[m.Nom]})
	}
	sort.SliceStable(l, func(i, j int) bool {
		a, b := l[i].Recu+l[i].Envoye, l[j].Recu+l[j].Envoye
		if a != b {
			return a > b
		}
		return l[i].Nom < l[j].Nom
	})
	var out []machineDirectBP
	for i, m := range l {
		m.Top = i < topDirectBP
		if m.Top || m.Epinglee {
			out = append(out, m)
		}
	}
	return out
}

// --- Page ----------------------------------------------------------------------------

// donneesDirectBP : la période « En direct » de la page.
type donneesDirectBP struct {
	Flux                 string // flux de la page ("" : aucune machine en direct)
	Site, Type, Nom      string
	Seules               bool
	Epingles             string // « a,b » (champ caché du formulaire, liens)
	NbEpingles           int
	Types                [][2]string
	Lignes               []ligneDirectBP
	NbSuivies, NbAnciens int
	DureeMax             int         // secondes de direct avant « Continuer en direct »
	Reste                string      // « 15 min 00 s » (avant le premier relevé)
	Categories           []lienFlux  // grisées : mesurées sur 15 min seulement
	Champs               [][2]string // champs cachés du formulaire des filtres
}

// ligneDirectBP : une machine du tableau (valeurs posées chaque seconde par la page).
type ligneDirectBP struct {
	Rang               int
	Nom, Lien, Detail  string
	Direct, Epinglee   bool
	Top                bool
	MoyRecu, MoyEnvoye string // moyenne de la minute (agent sans direct)
}

func (c *Console) vueDirectBP(q *req, d *donneesBP, ms []flotte.InfoMachine, sites map[string]bool, v url.Values) {
	fiches := make(map[string]flotte.InfoMachine, len(ms))
	for _, m := range ms {
		fiches[m.Nom] = m
	}
	f := lireFiltreDirectBP(v, sites, fiches)
	d.Site = f.Site
	types := make([][2]string, 0, len(typesDirectBP))
	for _, t := range typesDirectBP {
		types = append(types, [2]string{t[0], q.T(t[1])})
	}
	x := &donneesDirectBP{Site: f.Site, Type: f.Type, Nom: f.Nom, Seules: f.Seules, Epingles: strings.Join(f.Epingles, ","),
		NbEpingles: len(f.Epingles), Types: types, DureeMax: int(dureeMaxDirect / time.Second),
		Reste: texteSecondesBP(int(dureeMaxDirect / time.Second))}
	d.Direct = x
	x.Champs = [][2]string{{"periode", periodeDirectBP}}
	if x.Epingles != "" {
		x.Champs = append(x.Champs, [2]string{"epingles", x.Epingles})
	}
	// Autres catégories : pas mesurées en direct, lien vers la période 15 min.
	quinze := func(vue, ancre string) string {
		w := url.Values{"periode": {"15min"}}
		if vue != "" {
			w.Set("vue", vue)
		}
		if f.Site != "" {
			w.Set("site", f.Site)
		}
		return "/bandwidth?" + w.Encode() + ancre
	}
	x.Categories = []lienFlux{
		{q.T("VM et conteneurs Proxmox"), quinze("", "#bp-vm"), false},
		{q.T("Appareils du LAN"), quinze("", "#bp-lan"), false},
		{q.T("Conteneurs Docker"), quinze("", "#bp-docker"), false},
		{q.T("Par adresse"), quinze("adresses", ""), false},
	}
	e := c.infosDirectBP(q.r.Context(), q.t)
	if e.erreur != "" {
		d.Erreur = q.T(e.erreur)
	}
	moy := formatBP{debit: true, duree: 1, l: q.l}
	var suivies []string
	for i, m := range selectionDirectBP(ms, e, f) {
		l := ligneDirectBP{Rang: i + 1, Nom: m.Nom, Lien: "/machines/" + url.PathEscape(m.Nom),
			Detail: joindreBP(m.Site, q.T(libelleTypeBP(m.Type)), roleBPL(q.l, m.Role)), Direct: m.Direct, Epinglee: m.Epinglee, Top: m.Top}
		if m.Direct {
			suivies = append(suivies, m.Nom)
		} else {
			l.MoyRecu, l.MoyEnvoye = "—", "—" // pas de relevé du réseau sur la dernière minute
			if m.Mesure {
				l.MoyRecu, l.MoyEnvoye = moy.texte(m.Recu), moy.texte(m.Envoye)
			}
			x.NbAnciens++
		}
		x.Lignes = append(x.Lignes, l)
	}
	x.NbSuivies = len(suivies)
	if len(suivies) > 0 {
		x.Flux = "/bandwidth/live?" + url.Values{"m": {strings.Join(suivies, ",")}}.Encode()
	}
}

// --- Flux ----------------------------------------------------------------------------

// pointDirectBP : un message par seconde : machine, reçu, envoyé (octets/s).
type pointDirectBP struct {
	T int64    `json:"t"`
	M [][3]any `json:"m"`
}

// suivieBP : une machine du flux.
type suivieBP struct {
	nom string
	id  int64
}

// secondeDirectBP : le message d'une seconde : le dernier relevé de chaque
// machine, s'il est neuf (pas déjà envoyé) et frais (un agent arrêté ne
// laisse pas sa dernière valeur affichée). dernier : heure du dernier
// relevé envoyé, par machine (mis à jour).
func secondeDirectBP(h *direct.Hub, l []suivieBP, dernier []int64, t time.Time) pointDirectBP {
	p := pointDirectBP{T: t.UnixMilli()}
	for i, s := range l {
		d, ok := h.Dernier(s.id)
		if !ok || d.T <= dernier[i] || t.UnixMilli()-d.T > fraisDirectBP.Milliseconds() {
			continue
		}
		dernier[i] = d.T
		p.M = append(p.M, [3]any{s.nom, math.Round(d.NetRecu), math.Round(d.NetEnvoye)})
	}
	return p
}

// fluxDirectBP : flux de la page (machines données par la page, 20 au plus,
// avec la capacité direct). Droit et session : ceux de la page.
func (c *Console) fluxDirectBP(q *req) {
	if c.opt.Direct == nil {
		http.Error(q.w, "introuvable", http.StatusNotFound)
		return
	}
	noms := strings.Split(q.r.URL.Query().Get("m"), ",")
	if len(noms) > direct.MaxMachinesReseau {
		http.Error(q.w, "trop de machines", http.StatusBadRequest)
		return
	}
	ms, err := c.machines(q.r.Context())
	if err != nil {
		http.Error(q.w, "machines illisibles", http.StatusServiceUnavailable)
		return
	}
	parNom := make(map[string]flotte.InfoMachine, len(ms))
	for _, m := range ms {
		parNom[m.Nom] = m
	}
	var l []suivieBP
	var ids []int64
	vus := map[string]bool{}
	for _, n := range noms {
		m, ok := parNom[n]
		if !ok || vus[n] || !candidatDirectBP(m) || !flotte.ACapacite(m.Capacites, protocole.CapaciteDirect) {
			continue // inconnue, en double, sans agent ou agent trop ancien
		}
		vus[n] = true
		l = append(l, suivieBP{n, m.ID})
		ids = append(ids, m.ID)
	}
	if len(l) == 0 {
		http.Error(q.w, "aucune machine en direct", http.StatusConflict)
		return
	}
	a, ok := c.opt.Direct.AbonnerReseau(ids)
	if !ok {
		http.Error(q.w, "trop de pages en direct", http.StatusTooManyRequests)
		return
	}
	defer c.opt.Direct.Desabonner(a)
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
	// Début : machines suivies, durée, et les relevés déjà en mémoire (une
	// autre page les regardait) : les courbes se remplissent tout de suite.
	maintenant := c.maintenant()
	debut := struct {
		Machines []string                `json:"machines"`
		Max      int                     `json:"max"`
		T        int64                   `json:"t"`
		Histo    map[string][][3]float64 `json:"histo,omitempty"`
	}{Max: int(dureeMaxDirect / time.Second), T: maintenant.UnixMilli(), Histo: map[string][][3]float64{}}
	dernier := make([]int64, len(l)) // heure du dernier relevé envoyé, par machine
	for i, s := range l {
		debut.Machines = append(debut.Machines, s.nom)
		hs := c.opt.Direct.Historique(s.id, maintenant.Add(-fenetreDirectBP).UnixMilli())
		for k := range hs {
			hs[k][1], hs[k][2] = math.Round(hs[k][1]), math.Round(hs[k][2])
			dernier[i] = int64(hs[k][0])
		}
		if len(hs) > 0 {
			debut.Histo[s.nom] = hs
		}
	}
	if !envoyer("debut", debut) {
		return
	}
	fin := time.NewTimer(dureeMaxDirect)
	defer fin.Stop()
	seconde := time.NewTicker(rythmeDirectBP)
	defer seconde.Stop()
	valable := c.gardeFlux(q) // session et compte revérifiés (revue du 28/11)
	silence := 0              // secondes sans rien envoyer (battement à 15)
	for {
		if !valable() {
			envoyer("fin", map[string]string{"raison": "session"})
			return
		}
		select {
		case <-q.r.Context().Done():
			return
		case <-fin.C:
			envoyer("fin", map[string]string{"raison": "15 min"})
			return
		case <-seconde.C:
		}
		p := secondeDirectBP(c.opt.Direct, l, dernier, c.maintenant())
		if len(p.M) > 0 {
			silence = 0
			if !envoyer("point", p) {
				return
			}
			continue
		}
		// Rien de neuf (agents pas encore réveillés) : ligne vide toutes
		// les 15 s pour garder la connexion (proxy, nginx).
		if silence++; silence >= int(battementFlux/rythmeDirectBP) {
			silence = 0
			if !ecrire(": \n\n") {
				return
			}
		}
	}
}

// texteSecondesBP : « 15 min 00 s » (bandeau du direct, avant le JS).
func texteSecondesBP(s int) string {
	return strconv.Itoa(s/60) + " min " + strconv.Itoa(s%60/10) + strconv.Itoa(s%10) + " s"
}
