// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"math"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/trafic"
)

// Page « Bande passante » (demande du 30/11, maquettes validées) : qui
// consomme le plus, machines, VM, appareils du LAN et conteneurs (onglet
// « Consommateurs »), et par adresse d'après le résumé NetFlow d'OPNsense
// (onglet « Par adresse »).
//
// Consommateurs : tout vient des métriques déjà reçues, lues par le
// lecteur restreint de l'interface (mêmes limites que les tableaux) :
// 7 requêtes au plus par ouverture de page (2 machines, 2 VM, 1 UniFi,
// 2 Docker), sans filtre de site (le filtre est fait ici, sur la fiche de
// chaque machine) : le résultat est gardé dureeCacheBP par période, quel
// que soit le site choisi. Volume = increase sur la période ; débit moyen
// = volume / durée.
//
// Par adresse : base SQLite (paquet trafic), une lecture groupée par
// ouverture de page, gardée dureeCacheBP par (période, site).
//
// Droit : celui de « Flux bloqués » (tout compte connecté, lecture seule
// comprise). Aucune donnée de cette page n'est écrite dans le journal.

// periodeBP : une période proposée.
type periodeBP struct {
	Cle, Nom string
	Duree    time.Duration
	// Fenetre : écriture PromQL (et période des tableaux, lien « Courbe »).
	// Volume : fenêtre des compteurs. Au-delà d'une heure, sous-requête
	// (un point par pas) : mesure du 30/11, 300 machines et 25 h de
	// relevés, 24 h passe de ~575 ms à ~250-380 ms. Prix : à une remise à
	// zéro d'un compteur (redémarrage de la machine ou du conteneur), le
	// trafic d'un pas au plus (15 min, 1 h) n'est pas compté.
	Fenetre, Volume string
	// Auto : la page se recharge seule (secondes, 0 : jamais).
	Auto int
}

// Périodes proposées (« En direct » est à part : periodeDirectBP).
// 15 min (maquette du 30/11) : la page se recharge toute seule toutes les
// 30 s tant qu'elle est visible ; le cache est alors de 25 s (sinon rien
// ne bougerait d'un rechargement à l'autre).
var periodesBP = []periodeBP{
	{"15min", "15 min", 15 * time.Minute, "15m", "15m", autoBP},
	{"1h", "1 h", time.Hour, "1h", "1h", 0},
	{"24h", "24 h", 24 * time.Hour, "24h", "24h:15m", 0},
	{"7j", "7 j", 7 * 24 * time.Hour, "7d", "7d:1h", 0},
}

// cache : durée de garde du résultat de la période.
func (p periodeBP) cache() time.Duration {
	if p.Auto > 0 {
		return dureeCacheAutoBP
	}
	return dureeCacheBP
}

const (
	periodeBPDefaut = "24h"
	// periodeDirectBP : « ● En direct » (machines seulement, chaque seconde).
	periodeDirectBP = "direct"
	// autoBP : rechargement de la période 15 min (secondes).
	autoBP = 30
	// dureeCacheBP : résultat gardé pour les rafraîchissements.
	dureeCacheBP = 60 * time.Second
	// dureeCacheAutoBP : période rechargée seule (15 min) : sous les 30 s
	// du rechargement, pour que chaque rechargement relise les métriques.
	dureeCacheAutoBP = 25 * time.Second
	// cacheBPMax : entrées au plus (3 périodes × sites, vue adresses).
	cacheBPMax = 64
	// lignesBP : lignes montrées avant « Voir tout ».
	lignesBP = 5
	// adressesBP : lignes par genre lues pour l'onglet « Par adresse ».
	adressesBP = 200
	// lignesAdressesBP : lignes montrées avant « Voir tout » (par adresse).
	lignesAdressesBP = 10
	// versionAgentBP : première version de l'agent qui envoie le réseau des conteneurs.
	versionAgentBP = "0.6.37"
)

// Requêtes des classements (%s : durée PromQL). Sens : « recu » = reçu PAR
// l'élément (machine, VM, appareil, conteneur), « envoye » = envoyé par lui.
// Le lecteur refuse plus de 2 000 séries par requête : 1 500 machines par
// sens (une requête par sens : tout le grand parc), 900 par sens pour les
// autres (les deux sens dans une même requête).
const (
	// Machines : cartes physiques seulement (interfacesPhysiques, comme le
	// direct et « En ce moment ») : vmbr (pont Proxmox), bond, VLAN, veth,
	// tap, tunnels sont écartés. Sur un nœud Proxmox, la carte physique
	// porte déjà le trafic du nœud ET celui des invités qui sortent par
	// elle ; le pont vmbr0 porte celui du nœud une 2e fois (l'adresse du
	// nœud est sur le pont) : le compter doublerait le trafic du nœud.
	exprBPMachinesRecu   = `topk(1500, sum by (instance) (increase(node_network_receive_bytes_total{` + interfacesPhysiques + `}[%s])))`
	exprBPMachinesEnvoye = `topk(1500, sum by (instance) (increase(node_network_transmit_bytes_total{` + interfacesPhysiques + `}[%s])))`
	// VM et conteneurs Proxmox : compteurs vus de l'invité (l'agent
	// inverse déjà ceux des interfaces tap/veth du nœud).
	exprBPInvites = `label_replace(topk(900, sum by (instance, id, type) (increase(mirador_pve_invite_reseau_recus_octets_total[%[1]s]))), "sens", "recu", "", "")` +
		` or label_replace(topk(900, sum by (instance, id, type) (increase(mirador_pve_invite_reseau_envoyes_octets_total[%[1]s]))), "sens", "envoye", "", "")`
	// Nom de chaque invité : une seule série par (nœud, id) (revue du
	// 28/11 : topk évite un doublon après un renommage).
	exprBPInvitesInfo = `topk by (instance, id) (1, last_over_time(mirador_pve_invite_info[%s]))`
	// Appareils du LAN (UniFi) : rx_bytes / tx_bytes du contrôleur sont vus
	// du point d'accès ou du switch : « transmit » = ce que le point d'accès
	// a envoyé VERS l'appareil = reçu par l'appareil (le « Download » de
	// l'interface UniFi). D'où l'inversion ci-dessous.
	exprBPUnifi = `label_replace(topk(900, sum by (instance, name) (increase(unpoller_client_transmit_bytes_total[%[1]s]))), "sens", "recu", "", "")` +
		` or label_replace(topk(900, sum by (instance, name) (increase(unpoller_client_receive_bytes_total[%[1]s]))), "sens", "envoye", "", "")`
	// Détail des appareils encore connectés : filaire ou Wi-Fi, point d'accès.
	exprBPUnifiInfo = `max by (instance, name, wired, ap_name) (unpoller_client_uptime_seconds)`
	// Conteneurs Docker (agent 0.6.37 et plus) : vus du conteneur.
	exprBPDocker = `label_replace(topk(900, sum by (instance, name, project) (increase(node_docker_container_network_receive_bytes_total[%[1]s]))), "sens", "recu", "", "")` +
		` or label_replace(topk(900, sum by (instance, name, project) (increase(node_docker_container_network_transmit_bytes_total[%[1]s]))), "sens", "envoye", "", "")`
	// Machines qui ont des conteneurs (pour dire « agent trop ancien »).
	exprBPDockerMachines = `count by (instance) (node_docker_container_running)`
)

// conso : un consommateur (octets sur la période), avant mise en forme.
type conso struct {
	Nom, Detail, Lien, Courbe string
	Instance                  string // machine qui l'a relevé (filtre Site)
	Recu, Envoye              float64
}

func (x conso) total() float64 { return x.Recu + x.Envoye }

// mesuresBP : les quatre classements d'une période (avant filtre du site).
type mesuresBP struct {
	Machines, Invites, Unifi, Docker []conso
	// DockerSansReseau : machines avec des conteneurs mais sans les séries
	// réseau des conteneurs (agent plus ancien que 0.6.37).
	DockerSansReseau []string
	Erreur           string
}

// taille : estimation de la mémoire gardée en cache (octets).
func (m *mesuresBP) taille() int {
	n := 0
	for _, l := range [][]conso{m.Machines, m.Invites, m.Unifi, m.Docker} {
		for _, x := range l {
			n += 120 + len(x.Nom) + len(x.Detail) + len(x.Lien) + len(x.Courbe) + len(x.Instance)
		}
	}
	return n
}

// cacheBP : résultats gardés dureeCacheBP (consommateurs par période,
// adresses par période et site).
type cacheBP struct {
	mu       sync.Mutex
	mesures  map[string]entreeMesuresBP
	adresses map[string]entreeAdressesBP
	direct   entreeDirectBP // en direct : débits de la dernière minute et types (25 s)
}

type entreeMesuresBP struct {
	m      *mesuresBP
	expire time.Time
}

type entreeAdressesBP struct {
	b      trafic.Bilan
	err    error
	expire time.Time
}

func (c *Console) routesBandePassante() {
	c.mux.HandleFunc("GET /bande-passante", c.lecture(c.pageBandePassante))
	// Période 15 min : le corps de la page, rechargé toutes les 30 s.
	c.mux.HandleFunc("GET /fragments/bande-passante", c.lecture(c.fragmentBandePassante))
	// « En direct » : un seul flux pour la page (machines suivies).
	c.mux.HandleFunc("GET /bande-passante/direct", c.lecture(c.fluxDirectBP))
}

// lienBP : adresse de la page avec un paramètre changé (les autres gardés).
// Les filtres du direct (type, nom, seules) ne suivent que vers le direct ;
// les épingles suivent partout (on les retrouve en revenant au direct).
func lienBP(v url.Values, cle, val string) string {
	w := url.Values{}
	for _, k := range []string{"vue", "periode", "mode", "site", "voir", "type", "nom", "seules", "epingles"} {
		if x := v.Get(k); x != "" {
			w.Set(k, x)
		}
	}
	if cle == "vue" || cle == "periode" || cle == "site" {
		w.Del("voir") // « Voir tout » ne suit pas un changement de vue
	}
	if cle != "" {
		if val == "" {
			w.Del(cle)
		} else {
			w.Set(cle, val)
		}
	}
	if w.Get("periode") != periodeDirectBP {
		w.Del("type")
		w.Del("nom")
		w.Del("seules")
	}
	if len(w) == 0 {
		return "/bande-passante"
	}
	return "/bande-passante?" + w.Encode()
}

// ligneBP : une ligne d'un classement, prête à afficher.
type ligneBP struct {
	Rang                         int
	Nom, Detail, Lien, Courbe    string
	Recu, Envoye, Total          string
	Largeur, PartRecu            int  // barre : part du plus gros (%), part reçue dans la barre (%)
	Adresse                      bool // police fixe
	Pays, Drapeau, Local, NomLoc string
	Service                      string
}

// classementBP : une carte « classement » (tableau + Voir tout).
type classementBP struct {
	Cle, Titre, Icone, Colonne string
	Lignes                     []ligneBP
	N                          int
	Tout                       bool
	LienTout, LienMoins        string
	Vide                       string // message si aucune ligne
	Note                       string // remarque sous le tableau
	Genre                      string // adresses : lan, internet, service
}

// caseBP : une des trois cartes du haut.
type caseBP struct {
	Titre, Valeur, Texte, Classe string
}

type donneesBP struct {
	Vue, Periode, NomPeriode, Mode, Site string
	Vues, Periodes, Modes                []lienFlux
	Sites                                []string
	Champs                               [][2]string // champs cachés du choix du site
	Cases                                []caseBP
	Classements                          []classementBP
	Erreur                               string
	// Par adresse.
	SansNetflow  bool
	Exportateurs int
	GeoIP        bool
	// Auto : rechargement seul (secondes) de Fragment (période 15 min).
	Auto     int
	Fragment string
	// LienDirect : la période « En direct » ("" : direct indisponible).
	LienDirect string
	// Direct : période « En direct » (machines seulement).
	Direct *donneesDirectBP
}

func (c *Console) pageBandePassante(q *req) {
	d := c.donneesBandePassante(q)
	c.rendre(q, "bande-passante", "Bande passante", "bande-passante", d)
}

// fragmentBandePassante : le corps de la page (cartes et classements),
// rechargé toutes les 30 s par la période 15 min.
func (c *Console) fragmentBandePassante(q *req) {
	d := c.donneesBandePassante(q)
	c.pages.executer(q.w, http.StatusOK, "bande-passante-fragment", Page{CSRF: q.s.CSRF, Admin: q.admin(), D: d})
}

func (c *Console) donneesBandePassante(q *req) donneesBP {
	v := q.r.URL.Query()
	d := donneesBP{Vue: v.Get("vue"), Mode: v.Get("mode"), Site: strings.TrimSpace(v.Get("site"))}
	if d.Vue != "adresses" {
		d.Vue = "conso"
	}
	if d.Mode != "volume" {
		d.Mode = "debit"
	}
	choix := v.Get("periode")
	if choix == "" {
		choix = periodeBPDefaut
	}
	direct := choix == periodeDirectBP && c.opt.Direct != nil
	var p periodeBP
	for _, x := range periodesBP {
		if x.Cle == choix || (p.Cle == "" && x.Cle == periodeBPDefaut) {
			p = x // période inconnue : celle par défaut
		}
	}
	d.Periode, d.NomPeriode = p.Cle, p.Nom
	if direct {
		d.Periode, d.NomPeriode = periodeDirectBP, "En direct"
	}
	ctx := q.r.Context()
	ms, _ := c.machines(ctx)
	sites := map[string]bool{}
	fiches := make(map[string]flotte.InfoMachine, len(ms))
	for _, m := range ms {
		fiches[m.Nom] = m
		if m.Site != "" {
			sites[m.Site] = true
		}
	}
	// Épingles du direct : machines connues, 10 au plus (les liens de la
	// page ne reprennent que celles-là).
	if ep := lireFiltreDirectBP(v, sites, fiches).Epingles; len(ep) > 0 {
		v.Set("epingles", strings.Join(ep, ","))
	} else {
		v.Del("epingles")
	}
	if c.opt.Direct != nil {
		d.LienDirect = lienBP(v, "periode", periodeDirectBP)
		d.Periodes = append(d.Periodes, lienFlux{"En direct", d.LienDirect, direct})
	}
	for _, x := range periodesBP {
		d.Periodes = append(d.Periodes, lienFlux{x.Nom, lienBP(v, "periode", x.Cle), !direct && x.Cle == p.Cle})
	}
	if !direct && p.Auto > 0 {
		d.Auto = p.Auto
		// Même adresse que la page (période, site, vue, mode, Voir tout).
		d.Fragment = "/fragments" + lienBP(v, "", "")
	}
	d.Vues = []lienFlux{{"Consommateurs", lienBP(v, "vue", ""), d.Vue == "conso"}, {"Par adresse", lienBP(v, "vue", "adresses"), d.Vue == "adresses"}}
	d.Modes = []lienFlux{{"Débit moyen", lienBP(v, "mode", ""), d.Mode == "debit"}, {"Volume", lienBP(v, "mode", "volume"), d.Mode == "volume"}}
	for _, k := range []string{"vue", "periode", "mode", "epingles"} {
		if x := v.Get(k); x != "" {
			d.Champs = append(d.Champs, [2]string{k, x})
		}
	}
	for s := range sites {
		d.Sites = append(d.Sites, s)
	}
	sort.Strings(d.Sites)
	if d.Site != "" && !sites[d.Site] {
		d.Site = "" // site inconnu : tout le parc
	}
	if direct {
		c.vueDirectBP(q, &d, ms, sites, v)
		return d
	}
	f := formatBP{debit: d.Mode == "debit", duree: p.Duree.Seconds()}
	if d.Vue == "adresses" {
		c.vueAdressesBP(q, &d, p, f, v)
	} else {
		c.vueConsoBP(q, &d, p, f, fiches, v)
	}
	return d
}

// formatBP : octets → texte selon le mode (débit moyen en bit/s ou volume).
type formatBP struct {
	debit bool
	duree float64 // secondes
}

func (f formatBP) texte(octets float64) string {
	if f.debit {
		if f.duree <= 0 {
			return "—"
		}
		return formater(octets*8/f.duree, "bps", nil)
	}
	return formater(octets, "decbytes", nil)
}

// vueConsoBP : onglet « Consommateurs ».
func (c *Console) vueConsoBP(q *req, d *donneesBP, p periodeBP, f formatBP, fiches map[string]flotte.InfoMachine, v url.Values) {
	if c.lecteur == nil {
		d.Erreur = "métriques indisponibles"
		return
	}
	m := c.mesuresBP(q.r.Context(), p, q.t, fiches)
	if m.Erreur != "" {
		d.Erreur = m.Erreur
	}
	garder := func(l []conso) []conso {
		if d.Site == "" {
			return l
		}
		var out []conso
		for _, x := range l {
			if fiches[x.Instance].Site == d.Site {
				out = append(out, x)
			}
		}
		return out
	}
	machines := garder(m.Machines)
	// Trois cartes : tout le parc (cartes physiques des machines), plus gros.
	var recu, envoye float64
	for _, x := range machines {
		recu += x.Recu
		envoye += x.Envoye
	}
	quoi := "tout le parc"
	if d.Site != "" {
		quoi = "le site " + d.Site
	}
	d.Cases = []caseBP{
		{Titre: "Reçu par " + quoi, Valeur: f.texte(recu), Texte: "cartes réseau physiques des machines · " + d.NomPeriode, Classe: "recu"},
		{Titre: "Envoyé par " + quoi, Valeur: f.texte(envoye), Texte: "cartes réseau physiques des machines · " + d.NomPeriode, Classe: "envoye"},
		{Titre: "Plus gros consommateur", Valeur: "—", Texte: "aucune machine sur la période"},
	}
	if len(machines) > 0 && recu+envoye > 0 {
		x := machines[0] // déjà trié, le plus gros d'abord
		d.Cases[2].Valeur = x.Nom
		d.Cases[2].Texte = strconv.Itoa(int(math.Round(100*x.total()/(recu+envoye)))) + " % du total · " + f.texte(x.total())
	}
	voir := v.Get("voir")
	classe := func(cl, titre, icone, colonne string, l []conso, vide string) classementBP {
		k := classementBP{Cle: cl, Titre: titre, Icone: icone, Colonne: colonne, N: len(l), Tout: voir == cl, Vide: vide}
		k.LienTout, k.LienMoins = lienBP(v, "voir", cl), lienBP(v, "voir", "")+"#bp-"+cl
		montrees := l
		if !k.Tout && len(montrees) > lignesBP {
			montrees = montrees[:lignesBP]
		}
		plusGros := 0.0
		if len(l) > 0 {
			plusGros = l[0].total()
		}
		for i, x := range montrees {
			k.Lignes = append(k.Lignes, ligneBP{Rang: i + 1, Nom: x.Nom, Detail: x.Detail, Lien: x.Lien, Courbe: x.Courbe,
				Recu: f.texte(x.Recu), Envoye: f.texte(x.Envoye), Total: f.texte(x.total()),
				Largeur: pctBP(x.total(), plusGros), PartRecu: pctBP(x.Recu, x.total())})
		}
		return k
	}
	docker := garder(m.Docker)
	videDocker := "Aucun conteneur Docker relevé sur la période."
	if len(m.DockerSansReseau) > 0 && len(docker) == 0 {
		videDocker = "Le trafic des conteneurs nécessite l'agent " + versionAgentBP + " (ou plus récent) sur les machines Docker."
	}
	kd := classe("docker", "Conteneurs Docker", "conteneur", "Machine · projet", docker, videDocker)
	if n := len(m.DockerSansReseau); n > 0 && len(docker) > 0 {
		kd.Note = strconv.Itoa(n) + " " + accordSimple(n, "machine Docker n'envoie pas encore le trafic de ses conteneurs", "machines Docker n'envoient pas encore le trafic de leurs conteneurs") +
			" (nécessite l'agent " + versionAgentBP + ") : " + strings.Join(premiers(m.DockerSansReseau, 5), ", ") + "."
	}
	d.Classements = []classementBP{
		classe("machines", "Machines", "machines", "Site · type", machines, "Aucune machine n'envoie le trafic de ses cartes réseau sur la période."),
		classe("vm", "VM et conteneurs Proxmox", "base", "Type · nœud", garder(m.Invites), "Aucun invité Proxmox relevé sur la période (agent sur le nœud Proxmox)."),
		classe("lan", "Appareils du LAN", "wifi", "Liaison · point d'accès", garder(m.Unifi), "Aucun appareil UniFi relevé sur la période (collecteur UniFi)."),
		kd,
	}
}

// pctBP : part de a dans b, en % entier (1 % au moins pour un a non nul).
func pctBP(a, b float64) int {
	if b <= 0 || a <= 0 {
		return 0
	}
	p := int(math.Round(100 * a / b))
	return min(100, max(1, p))
}

// premiers : les n premiers éléments (« … » si plus).
func premiers(l []string, n int) []string {
	if len(l) <= n {
		return l
	}
	return append(append([]string(nil), l[:n]...), "…")
}

// mesuresBP : les quatre classements d'une période, gardés dureeCacheBP.
func (c *Console) mesuresBP(ctx context.Context, p periodeBP, t time.Time, fiches map[string]flotte.InfoMachine) *mesuresBP {
	cle, promql := p.Cle, p.Volume
	c.cacheBP.mu.Lock()
	if e, ok := c.cacheBP.mesures[cle]; ok && t.Before(e.expire) {
		c.cacheBP.mu.Unlock()
		return e.m
	}
	c.cacheBP.mu.Unlock()
	m := &mesuresBP{}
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
	pq := url.QueryEscape(p.Fenetre)
	// Machines.
	parMachine := map[string]*conso{}
	for i, expr := range []string{exprBPMachinesRecu, exprBPMachinesEnvoye} {
		for _, e := range lire(sprintfBP(expr, promql)) {
			inst := e.Etiquettes.Get("instance")
			if !valeurBP(e.Valeur) || inst == "" {
				continue
			}
			x := parMachine[inst]
			if x == nil {
				fi := fiches[inst]
				x = &conso{Nom: inst, Instance: inst, Detail: joindreBP(fi.Site, fi.Env), Lien: "/machines/" + url.PathEscape(inst),
					Courbe: "/machines/" + url.PathEscape(inst) + "?periode=" + pq + "#reseau"}
				parMachine[inst] = x
			}
			if i == 0 {
				x.Recu = e.Valeur
			} else {
				x.Envoye = e.Valeur
			}
		}
	}
	m.Machines = trierBP(parMachine)
	// VM et conteneurs Proxmox.
	noms := map[string][2]string{} // nœud|id → nom, type
	for _, e := range lire(sprintfBP(exprBPInvitesInfo, p.Fenetre)) {
		noms[e.Etiquettes.Get("instance")+"|"+e.Etiquettes.Get("id")] = [2]string{e.Etiquettes.Get("nom"), e.Etiquettes.Get("type")}
	}
	parInvite := map[string]*conso{}
	for _, e := range lire(sprintfBP(exprBPInvites, promql)) {
		inst, id := e.Etiquettes.Get("instance"), e.Etiquettes.Get("id")
		if !valeurBP(e.Valeur) || inst == "" || id == "" {
			continue
		}
		k := inst + "|" + id
		x := parInvite[k]
		if x == nil {
			nt := noms[k]
			if nt[1] == "" {
				nt[1] = e.Etiquettes.Get("type") // invité sans nom (assistant root absent)
			}
			nom, typ := nt[0], "VM"
			if nt[1] == "lxc" {
				typ = "LXC"
			}
			if nom == "" {
				nom = typ + " " + id
			}
			x = &conso{Nom: nom, Instance: inst, Detail: typ + " " + id + " · " + inst,
				Courbe: "/tableaux/proxmox?node=" + url.QueryEscape(inst) + "&periode=" + pq + "#machines-virtuelles-et-conteneurs"}
			// Fiche : la machine mirador du même nom (agent dans la VM),
			// sinon celle du nœud.
			if _, ok := fiches[nom]; ok {
				x.Lien = "/machines/" + url.PathEscape(nom)
			} else {
				x.Lien = "/machines/" + url.PathEscape(inst)
			}
			parInvite[k] = x
		}
		ajouterSens(x, e)
	}
	m.Invites = trierBP(parInvite)
	// Appareils du LAN (UniFi).
	details := map[string]string{}
	for _, e := range lire(exprBPUnifiInfo) {
		liaison := "Wi-Fi"
		if e.Etiquettes.Get("wired") == "true" {
			liaison = "filaire"
		}
		details[e.Etiquettes.Get("instance")+"|"+e.Etiquettes.Get("name")] = joindreBP(liaison, e.Etiquettes.Get("ap_name"))
	}
	parAppareil := map[string]*conso{}
	for _, e := range lire(sprintfBP(exprBPUnifi, promql)) {
		inst, nom := e.Etiquettes.Get("instance"), e.Etiquettes.Get("name")
		if !valeurBP(e.Valeur) || nom == "" {
			continue
		}
		k := inst + "|" + nom
		x := parAppareil[k]
		if x == nil {
			x = &conso{Nom: nom, Instance: inst, Detail: details[k], Courbe: "/tableaux/unifi?periode=" + pq + "#trafic"}
			if x.Detail == "" {
				x.Detail = "déconnecté"
			}
			parAppareil[k] = x
		}
		ajouterSens(x, e)
	}
	m.Unifi = trierBP(parAppareil)
	// Conteneurs Docker.
	parConteneur := map[string]*conso{}
	avecReseau := map[string]bool{}
	for _, e := range lire(sprintfBP(exprBPDocker, promql)) {
		inst, nom := e.Etiquettes.Get("instance"), e.Etiquettes.Get("name")
		if !valeurBP(e.Valeur) || inst == "" || nom == "" {
			continue
		}
		avecReseau[inst] = true
		k := inst + "|" + nom
		x := parConteneur[k]
		if x == nil {
			x = &conso{Nom: nom, Instance: inst, Detail: joindreBP(inst, e.Etiquettes.Get("project")),
				Lien:   "/conteneurs/" + url.PathEscape(inst) + "/" + url.PathEscape(nom),
				Courbe: "/tableaux/conteneur?instance=" + url.QueryEscape(inst) + "&name=" + url.QueryEscape(nom) + "&periode=" + pq + "#reseau"}
			parConteneur[k] = x
		}
		ajouterSens(x, e)
	}
	m.Docker = trierBP(parConteneur)
	for _, e := range lire(exprBPDockerMachines) {
		if inst := e.Etiquettes.Get("instance"); inst != "" && !avecReseau[inst] {
			m.DockerSansReseau = append(m.DockerSansReseau, inst)
		}
	}
	sort.Strings(m.DockerSansReseau)
	if len(erreurs) > 0 {
		m.Erreur = "lecture des métriques incomplète : " + erreurs[0]
	}
	// Erreur (serveur occupé, requête annulée) : pas gardée en cache.
	if len(erreurs) == 0 && ctx.Err() == nil {
		c.cacheBP.mu.Lock()
		if c.cacheBP.mesures == nil || len(c.cacheBP.mesures) >= cacheBPMax {
			c.cacheBP.mesures = map[string]entreeMesuresBP{}
		}
		c.cacheBP.mesures[cle] = entreeMesuresBP{m: m, expire: t.Add(p.cache())}
		c.cacheBP.mu.Unlock()
	}
	return m
}

// sprintfBP : la durée PromQL mise dans l'expression (%s ou %[1]s).
func sprintfBP(expr, promql string) string {
	return strings.NewReplacer("%[1]s", promql, "%s", promql).Replace(expr)
}

// valeurBP : volume utilisable (ni NaN, ni infini, ni négatif).
func valeurBP(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 }

// ajouterSens : valeur rangée selon l'étiquette « sens » de la requête.
func ajouterSens(x *conso, e alertes.Echantillon) {
	if e.Etiquettes.Get("sens") == "recu" {
		x.Recu = e.Valeur
	} else {
		x.Envoye = e.Valeur
	}
}

// joindreBP : « a · b » sans morceau vide.
func joindreBP(morceaux ...string) string {
	var l []string
	for _, m := range morceaux {
		if m != "" {
			l = append(l, m)
		}
	}
	return strings.Join(l, " · ")
}

// trierBP : du plus gros total au plus petit (nom ensuite) ; les éléments
// sans aucun trafic sur la période sont écartés.
func trierBP(m map[string]*conso) []conso {
	out := make([]conso, 0, len(m))
	for _, x := range m {
		if x.total() > 0 {
			out = append(out, *x)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].total() != out[j].total() {
			return out[i].total() > out[j].total()
		}
		return out[i].Nom < out[j].Nom
	})
	return out
}

// --- Par adresse -------------------------------------------------------------------

// vueAdressesBP : onglet « Par adresse » (résumés NetFlow).
func (c *Console) vueAdressesBP(q *req, d *donneesBP, p periodeBP, f formatBP, v url.Values) {
	duree := p.Duree
	ctx := q.r.Context()
	if c.opt.Trafic == nil {
		d.SansNetflow = true
		return
	}
	cle := d.Periode + "|" + d.Site
	c.cacheBP.mu.Lock()
	e, ok := c.cacheBP.adresses[cle]
	c.cacheBP.mu.Unlock()
	if !ok || !q.t.Before(e.expire) {
		e.b, e.err = c.opt.Trafic.Lire(ctx, q.t, duree, d.Site, adressesBP)
		e.expire = q.t.Add(p.cache())
		if e.err == nil {
			c.cacheBP.mu.Lock()
			if c.cacheBP.adresses == nil || len(c.cacheBP.adresses) >= cacheBPMax {
				c.cacheBP.adresses = map[string]entreeAdressesBP{}
			}
			c.cacheBP.adresses[cle] = e
			c.cacheBP.mu.Unlock()
		}
	}
	if e.err != nil {
		d.Erreur = "lecture du trafic par adresse : " + e.err.Error()
		return
	}
	b := e.b
	if b.Vide() {
		d.SansNetflow = true
		return
	}
	d.Exportateurs = b.Exportateurs
	// Débit moyen : sur la période réellement lue (par heure, elle commence
	// au début de la première heure).
	if s := b.Fin.Sub(b.Debut).Seconds(); s > 0 {
		f.duree = s
	}
	noms := c.nomsAdresses(ctx, q.t)
	d.GeoIP = c.opt.GeoIP != nil && lireInterface(ctx, c.db).GeoIP
	voir := v.Get("voir")
	var recu, envoye float64
	for _, l := range b.Internet {
		recu += float64(l.Recu)
		envoye += float64(l.Envoye)
	}
	d.Cases = []caseBP{
		{Titre: "Reçu d'Internet", Valeur: f.texte(recu), Texte: accordSimple(len(b.Internet), "1 destination", strconv.Itoa(len(b.Internet))+" plus grosses destinations") + " · " + d.NomPeriode, Classe: "recu"},
		{Titre: "Envoyé vers Internet", Valeur: f.texte(envoye), Texte: "résumé NetFlow de " + strconv.Itoa(b.Exportateurs) + " " + "pare-feu" + " · " + d.NomPeriode, Classe: "envoye"},
		{Titre: "Plus grosse adresse du LAN", Valeur: "—", Texte: "aucune sur la période"},
	}
	if len(b.LAN) > 0 {
		x := b.LAN[0]
		d.Cases[2].Valeur = x.Cle
		if n := noms[x.Cle]; n != "" {
			d.Cases[2].Valeur = n
		}
		tot := 0.0
		for _, l := range b.LAN {
			tot += float64(l.Total())
		}
		d.Cases[2].Texte = strconv.Itoa(pctBP(float64(x.Total()), tot)) + " % du LAN · " + f.texte(float64(x.Total()))
	}
	tableau := func(cl, titre, icone, genre string, ls []trafic.Ligne, vide string) classementBP {
		k := classementBP{Cle: cl, Titre: titre, Icone: icone, Genre: genre, N: len(ls), Tout: voir == cl, Vide: vide}
		k.LienTout, k.LienMoins = lienBP(v, "voir", cl), lienBP(v, "voir", "")+"#bp-"+cl
		montrees := ls
		if !k.Tout && len(montrees) > lignesAdressesBP {
			montrees = montrees[:lignesAdressesBP]
		}
		plusGros := 0.0
		if len(ls) > 0 {
			plusGros = float64(ls[0].Total())
		}
		for i, l := range montrees {
			x := ligneBP{Rang: i + 1, Nom: l.Cle, Adresse: true,
				Recu: f.texte(float64(l.Recu)), Envoye: f.texte(float64(l.Envoye)), Total: f.texte(float64(l.Total())),
				Largeur: pctBP(float64(l.Total()), plusGros), PartRecu: pctBP(float64(l.Recu), float64(l.Total()))}
			switch genre {
			case "lan":
				x.Detail = noms[l.Cle]
				if x.Detail != "" {
					x.Lien = "/machines/" + url.PathEscape(x.Detail)
				}
			case "internet":
				if d.GeoIP {
					if a, err := netip.ParseAddr(l.Cle); err == nil {
						x.Pays = c.opt.GeoIP.Pays(a)
						x.Drapeau = drapeau(x.Pays)
						x.Pays = nomPaysOuCode(x.Pays)
					}
				}
				x.Local, x.NomLoc = l.Local, noms[l.Local]
			case "service":
				x.Service = nomsServices[l.Cle]
			}
			k.Lignes = append(k.Lignes, x)
		}
		return k
	}
	d.Classements = []classementBP{
		tableau("adr-lan", "Adresses du LAN", "machines", "lan", b.LAN, "Aucune adresse du LAN sur la période."),
		tableau("adr-internet", "Destinations Internet", "globe", "internet", b.Internet, "Aucune destination Internet sur la période."),
		tableau("adr-services", "Services", "reseau", "service", b.Services, "Aucun service sur la période."),
	}
}

// nomsAdresses : adresse → machine mirador qui la porte (relevée par
// l'agent ou le collecteur, mirador_adresse_info). Les appareils UniFi ne
// sont pas nommés : le collecteur UniFi n'envoie pas leur adresse IP.
func (c *Console) nomsAdresses(ctx context.Context, t time.Time) map[string]string {
	out := map[string]string{}
	if c.lecteur == nil {
		return out
	}
	ech, err := c.instant(ctx, `max by (instance, adresse) (last_over_time(mirador_adresse_info[1h]))`, t)
	if err != nil {
		return out
	}
	for _, e := range ech {
		a, err := netip.ParseAddr(e.Etiquettes.Get("adresse"))
		if err != nil {
			continue
		}
		cle := a.Unmap().String()
		// Plusieurs machines pour une adresse (même adresse privée sur deux
		// sites) : la première par ordre alphabétique, toujours la même.
		if n := e.Etiquettes.Get("instance"); out[cle] == "" || n < out[cle] {
			out[cle] = n
		}
	}
	return out
}
