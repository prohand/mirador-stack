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

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/trafic"
)

// Page « Bande passante » (demande du 30/11, maquettes validées) : qui
// consomme le plus, machines, VM, appareils du LAN et conteneurs, et par
// adresse d'après le résumé NetFlow d'OPNsense.
//
// Navigation (maquette du 21/12, SPEC § 260) : deux lignes qui ne bougent
// jamais, « Quoi » (un onglet par source, avec son nombre d'éléments) et
// « Quand » (En direct, 15 min, 1 h, 24 h, 7 j), le site en haut à droite.
// Un seul classement affiché à la fois. Une seule unité par écran (SPEC
// § 275) : volume (Mo, Go) sur les périodes, débit (Mbit/s) en direct.
// Toute l'aide dans un bloc replié.
//
// Consommateurs : tout vient des métriques déjà reçues, lues par le
// lecteur restreint de l'interface (mêmes limites que les tableaux) :
// 8 requêtes par ouverture de page (2 machines, 2 VM, 2 UniFi, 2 Docker),
// sans filtre de site (le filtre est fait ici, sur la fiche de chaque
// machine) : le résultat est gardé dureeCacheBP par période, quel que soit
// le site choisi. Volume = increase sur la période ; débit moyen = volume /
// durée. 24 h et 7 j : heures précalculées en tâche de fond, seule la fin
// (heure en cours) est lue à l'ouverture (bande_passante_heures.go).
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
	// Volume : fenêtre des compteurs en lecture directe. Au-delà d'une
	// heure, sous-requête (un point par pas ; mesure du 30/11, 300 machines
	// et 25 h de relevés : 24 h passe de ~575 ms à ~250-380 ms ; prix : à
	// une remise à zéro d'un compteur, le trafic d'un pas au plus, 15 min
	// ou 1 h, n'est pas compté). Ne sert plus en 24 h et 7 j qu'aux essais
	// (comparaison avec le précalcul par heure).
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
	// lignesBP : lignes montrées avant « Voir tout » (un seul classement
	// affiché à la fois depuis le 21/12 : 10 lignes au lieu de 5).
	lignesBP = 10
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
	// Calcul : heures de la période pas encore précalculées (lues
	// directement, plus lentement).
	Calcul int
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
	c.mux.HandleFunc("GET /bandwidth", c.lecture(c.pageBandePassante))
	// Période 15 min : le corps de la page, rechargé toutes les 30 s.
	c.mux.HandleFunc("GET /fragments/bandwidth", c.lecture(c.fragmentBandePassante))
	// « En direct » : un seul flux pour la page (machines suivies).
	c.mux.HandleFunc("GET /bandwidth/live", c.lecture(c.fluxDirectBP))
}

// lienBP : adresse de la page avec un paramètre changé (les autres gardés).
// Les filtres du direct (type, nom, seules) ne suivent que vers le direct ;
// les épingles suivent partout (on les retrouve en revenant au direct).
func lienBP(v url.Values, cle, val string) string {
	w := url.Values{}
	for _, k := range []string{"vue", "periode", "site", "voir", "type", "nom", "seules", "epingles"} {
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
		return "/bandwidth"
	}
	return "/bandwidth?" + w.Encode()
}

// ligneBP : une ligne d'un classement, prête à afficher.
type ligneBP struct {
	Rang                         int
	Nom, Detail, Lien, Courbe    string
	Recu, Envoye, Total          string
	Moyen                        string // débit moyen du total (info-bulle)
	Largeur, PartRecu            int    // barre : part du plus gros (%), part reçue dans la barre (%)
	Adresse                      bool   // police fixe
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

// Sources de la page (onglets « Quoi », paramètre vue). Machines : pas de
// paramètre (page par défaut). « conso » (avant le 21/12) = machines.
const (
	vueMachinesBP = "machines"
	vueInvitesBP  = "vm"
	vueUnifiBP    = "lan"
	vueDockerBP   = "docker"
	vueAdressesBP = "adresses"
)

// sourcesBP : ordre des onglets, nom, et explication d'une source vide.
var sourcesBP = []struct{ Cle, Nom, Vide string }{
	{vueMachinesBP, "Machines", "Aucune machine n'envoie le trafic de ses cartes réseau sur la période."},
	{vueInvitesBP, "VM Proxmox", "Aucun invité Proxmox relevé sur la période (agent sur le nœud Proxmox)."},
	{vueUnifiBP, "Appareils UniFi", "Aucun appareil UniFi relevé sur la période (collecteur UniFi)."},
	{vueDockerBP, "Conteneurs", "Aucun conteneur Docker relevé sur la période."},
	{vueAdressesBP, "Adresses IP", "Aucun trafic par adresse reçu (NetFlow d'OPNsense, à régler)."},
}

// vueBP : source demandée (inconnue : machines).
func vueBP(s string) string {
	for _, x := range sourcesBP {
		if x.Cle == s {
			return s
		}
	}
	return vueMachinesBP
}

// ongletBP : un onglet « Quoi ».
type ongletBP struct {
	Nom, Lien, Titre string
	Actif, Vide      bool
	N                int
	AvecN            bool // nombre connu (pas en direct)
}

// choixPeriodeBP : un choix « Quand ».
type choixPeriodeBP struct {
	Nom, Lien, Titre string
	Actif, Direct    bool
	Grise            bool // « En direct » hors de l'onglet Machines
}

// caseBP : une des trois cartes du haut.
type caseBP struct {
	Titre, Valeur, Texte, Classe string
	Moyen                        string // débit moyen (info-bulle de la valeur)
}

type donneesBP struct {
	Vue, Periode, NomPeriode, Site string
	Sources                        []ongletBP
	Periodes                       []choixPeriodeBP
	// Info : « volume sur 15 min » (à côté des périodes).
	Info        string
	Sites       []string
	Champs      [][2]string // champs cachés du choix du site
	Cases       []caseBP
	Classements []classementBP
	Erreur      string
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
	// Calcul : « calcul en cours : N heures » (précalcul pas fini).
	Calcul string
}

func (c *Console) pageBandePassante(q *req) {
	d := c.donneesBandePassante(q)
	c.rendre(q, "bande-passante", "Bande passante", "bande-passante", d)
}

// fragmentBandePassante : le corps de la page (cartes et classements),
// rechargé toutes les 30 s par la période 15 min.
func (c *Console) fragmentBandePassante(q *req) {
	d := c.donneesBandePassante(q)
	c.gab(q.l).executer(q.w, http.StatusOK, "bande-passante-fragment", Page{CSRF: q.s.CSRF, Admin: q.admin(), D: d})
}

func (c *Console) donneesBandePassante(q *req) donneesBP {
	v := q.r.URL.Query()
	d := donneesBP{Vue: vueBP(v.Get("vue")), Site: strings.TrimSpace(v.Get("site"))}
	choix := v.Get("periode")
	if choix == "" {
		choix = periodeBPDefaut
	}
	// « En direct » : machines seulement (l'onglet Machines est forcé).
	direct := choix == periodeDirectBP && c.opt.Direct != nil
	if direct {
		d.Vue = vueMachinesBP
	}
	if d.Vue == vueMachinesBP {
		v.Del("vue")
	} else {
		v.Set("vue", d.Vue)
	}
	var p periodeBP
	for _, x := range periodesBP {
		if x.Cle == choix || (p.Cle == "" && x.Cle == periodeBPDefaut) {
			p = x // période inconnue : celle par défaut
		}
	}
	d.Periode, d.NomPeriode = p.Cle, q.V(p.Nom)
	if direct {
		d.Periode, d.NomPeriode = periodeDirectBP, q.T("En direct")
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
	// « Quand » : En direct (onglet Machines seulement), puis les périodes.
	if c.opt.Direct != nil {
		x := choixPeriodeBP{Nom: q.T("En direct"), Actif: direct, Direct: true}
		if d.Vue == vueMachinesBP {
			x.Lien = lienBP(v, "periode", periodeDirectBP)
			d.LienDirect = x.Lien
		} else {
			x.Grise, x.Titre = true, q.T("En direct : machines seulement")
		}
		d.Periodes = append(d.Periodes, x)
	}
	for _, x := range periodesBP {
		d.Periodes = append(d.Periodes, choixPeriodeBP{Nom: q.V(x.Nom), Lien: lienBP(v, "periode", x.Cle), Actif: !direct && x.Cle == p.Cle})
	}
	// « Quoi » : un onglet par source. Depuis le direct, les autres sources
	// s'ouvrent sur 15 min (elles ne sont pas mesurées en direct).
	for _, x := range sourcesBP {
		w := url.Values{}
		for k, l := range v {
			w[k] = l
		}
		if direct && x.Cle != vueMachinesBP {
			w.Set("periode", "15min")
		}
		cle := x.Cle
		if cle == vueMachinesBP {
			cle = ""
		}
		d.Sources = append(d.Sources, ongletBP{Nom: q.T(x.Nom), Lien: lienBP(w, "vue", cle), Actif: x.Cle == d.Vue})
	}
	if !direct {
		// Toujours un volume (SPEC § 275) : avant, 15 min et 1 h montraient
		// un débit moyen et 24 h et 7 j un volume, sous les mêmes titres.
		d.Info = q.Tf("volume sur %s", d.NomPeriode)
	}
	if !direct && p.Auto > 0 {
		d.Auto = p.Auto
		// Même adresse que la page (période, site, vue, Voir tout).
		d.Fragment = "/fragments" + lienBP(v, "", "")
	}
	for _, k := range []string{"vue", "periode", "epingles"} {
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
	f := formatBP{duree: p.Duree.Seconds(), l: q.l}
	// Nombres des onglets : les quatre classements sont lus ensemble (une
	// lecture gardée 60 s par période, 25 s en 15 min) ; les adresses, une
	// lecture SQLite gardée de même par période et site (40 à 113 ms).
	var m *mesuresBP
	if c.lecteur != nil {
		m = c.mesuresBP(ctx, p, q.t, fiches)
	}
	b, errB := c.bilanBP(q, d.Periode, d.Site, p)
	c.compterSourcesBP(&d, m, fiches, b, errB)
	if d.Vue == vueAdressesBP {
		c.vueAdressesBP(q, &d, f, v, b, errB)
	} else {
		c.vueConsoBP(q, &d, m, f, fiches, v)
	}
	return d
}

// garderSiteBP : éléments relevés par une machine du site choisi.
func garderSiteBP(l []conso, site string, fiches map[string]flotte.InfoMachine) []conso {
	if site == "" {
		return l
	}
	var out []conso
	for _, x := range l {
		if fiches[x.Instance].Site == site {
			out = append(out, x)
		}
	}
	return out
}

// listeBP : classement d'une source (avant filtre du site).
func (m *mesuresBP) liste(vue string) []conso {
	switch vue {
	case vueInvitesBP:
		return m.Invites
	case vueUnifiBP:
		return m.Unifi
	case vueDockerBP:
		return m.Docker
	}
	return m.Machines
}

// compterSourcesBP : nombre d'éléments de chaque onglet (site compris) ;
// un onglet vide est grisé, son explication en info-bulle.
func (c *Console) compterSourcesBP(d *donneesBP, m *mesuresBP, fiches map[string]flotte.InfoMachine, b trafic.Bilan, errB error) {
	for i, x := range sourcesBP {
		o := &d.Sources[i]
		switch {
		case x.Cle == vueAdressesBP:
			if c.opt.Trafic == nil || errB != nil {
				continue // nombre inconnu
			}
			o.N, o.AvecN = len(b.LAN), true
		case m != nil && m.Erreur == "":
			o.N, o.AvecN = len(garderSiteBP(m.liste(x.Cle), d.Site, fiches)), true
		default:
			continue
		}
		o.Vide = o.N == 0
		if o.Vide {
			o.Titre = x.Vide
		}
	}
}

// formatBP : octets → texte : le volume (affiché) et son débit moyen sur la
// période (info-bulle ; affiché seulement en direct).
type formatBP struct {
	duree float64     // secondes
	l     i18n.Langue // langue de la page (« 1,2 Mo » → « 1.2 MB »)
}

func (f formatBP) texte(octets float64) string {
	return i18n.Valeur(f.l, formater(octets, "decbytes", nil))
}

func (f formatBP) debit(octets float64) string {
	if f.duree <= 0 {
		return "—"
	}
	return i18n.Valeur(f.l, formater(octets*8/f.duree, "bps", nil))
}

// moyen : info-bulle « débit moyen : 1,9 Mbit/s ».
func (f formatBP) moyen(octets float64) string {
	return i18n.Tf(f.l, "débit moyen : %s", f.debit(octets))
}

// detailBPL : détail d'un appareil (« filaire · borne », « déconnecté »)
// dans une langue ; le nom de la borne ne change pas.
func detailBPL(l i18n.Langue, s string) string {
	if l == i18n.FR {
		return s
	}
	if s == "déconnecté" {
		return i18n.T(l, s)
	}
	if r, ok := strings.CutPrefix(s, "filaire"); ok {
		return i18n.T(l, "filaire") + r
	}
	return s
}

// vueConsoBP : onglets Machines, VM Proxmox, Appareils UniFi, Conteneurs
// (un seul classement affiché : celui de l'onglet choisi).
func (c *Console) vueConsoBP(q *req, d *donneesBP, m *mesuresBP, f formatBP, fiches map[string]flotte.InfoMachine, v url.Values) {
	if m == nil {
		d.Erreur = q.T("métriques indisponibles")
		return
	}
	if m.Erreur != "" {
		d.Erreur = q.T(m.Erreur)
	}
	if m.Calcul > 0 {
		d.Calcul = accorderTexteL(q.l, q.Tf("calcul en cours : %d heure(s)", m.Calcul))
	}
	l := garderSiteBP(m.liste(d.Vue), d.Site, fiches)
	// Trois cartes : reçu, envoyé (toute la source), le plus gros.
	var recu, envoye float64
	for _, x := range l {
		recu += x.Recu
		envoye += x.Envoye
	}
	var quoi, texte string
	switch d.Vue {
	case vueMachinesBP:
		quoi, texte = q.T("tout le parc"), q.T("cartes réseau physiques des machines")
		if d.Site != "" {
			quoi = q.Tf("le site %s", d.Site)
		}
	case vueInvitesBP:
		quoi = q.T("les VM et LXC")
	case vueUnifiBP:
		quoi = q.T("les appareils UniFi")
	case vueDockerBP:
		quoi = q.T("les conteneurs")
	}
	if d.Vue != vueMachinesBP && d.Site != "" {
		texte = q.Tf("site %s", d.Site)
	}
	texte = joindreBP(texte, d.NomPeriode)
	d.Cases = []caseBP{
		{Titre: q.Tf("Reçu par %s", quoi), Valeur: f.texte(recu), Moyen: f.moyen(recu), Texte: texte, Classe: "recu"},
		{Titre: q.Tf("Envoyé par %s", quoi), Valeur: f.texte(envoye), Moyen: f.moyen(envoye), Texte: texte, Classe: "envoye"},
		{Titre: q.T("Plus gros consommateur"), Valeur: "—", Texte: q.T("aucun sur la période")},
	}
	if len(l) == 0 {
		d.Cases = nil // source vide : pas de cartes à « 0 o », l'explication suffit
	}
	if len(l) > 0 && recu+envoye > 0 {
		x := l[0] // déjà trié, le plus gros d'abord
		d.Cases[2].Valeur = x.Nom
		d.Cases[2].Texte = q.Tf("%d %% du total · %s", int(math.Round(100*x.total()/(recu+envoye))), f.texte(x.total()))
	}
	voir := v.Get("voir")
	var src struct{ Cle, Nom, Vide string }
	for _, x := range sourcesBP {
		if x.Cle == d.Vue {
			src = x
		}
	}
	icones := map[string]string{vueMachinesBP: "machines", vueInvitesBP: "base", vueUnifiBP: "wifi", vueDockerBP: "conteneur"}
	colonnes := map[string]string{vueMachinesBP: "Site · type", vueInvitesBP: "Type · nœud", vueUnifiBP: "Liaison · point d'accès", vueDockerBP: "Machine · projet"}
	k := classementBP{Cle: d.Vue, Titre: q.T(src.Nom), Icone: icones[d.Vue], Colonne: q.T(colonnes[d.Vue]), N: len(l), Tout: voir == d.Vue, Vide: q.T(src.Vide)}
	k.LienTout, k.LienMoins = lienBP(v, "voir", d.Vue), lienBP(v, "voir", "")+"#bp-"+d.Vue
	montrees := l
	if !k.Tout && len(montrees) > lignesBP {
		montrees = montrees[:lignesBP]
	}
	plusGros := 0.0
	if len(l) > 0 {
		plusGros = l[0].total()
	}
	for i, x := range montrees {
		k.Lignes = append(k.Lignes, ligneBP{Rang: i + 1, Nom: x.Nom, Detail: detailBPL(q.l, x.Detail), Lien: x.Lien, Courbe: x.Courbe,
			Recu: f.texte(x.Recu), Envoye: f.texte(x.Envoye), Total: f.texte(x.total()), Moyen: f.moyen(x.total()),
			Largeur: pctBP(x.total(), plusGros), PartRecu: pctBP(x.Recu, x.total())})
	}
	if d.Vue == vueDockerBP {
		if len(m.DockerSansReseau) > 0 && len(l) == 0 {
			k.Vide = q.Tf("Le trafic des conteneurs nécessite l'agent %s (ou plus récent) sur les machines Docker.", versionAgentBP)
		}
		if n := len(m.DockerSansReseau); n > 0 && len(l) > 0 {
			k.Note = strconv.Itoa(n) + " " + accordSimple(n, "machine Docker n'envoie pas encore le trafic de ses conteneurs", "machines Docker n'envoient pas encore le trafic de leurs conteneurs") +
				" (nécessite l'agent " + versionAgentBP + ") : " + strings.Join(premiers(m.DockerSansReseau, 5), ", ") + "."
			if q.l != i18n.FR {
				// Une seule phrase anglaise pour 1 ou plusieurs machines (accordée).
				k.Note = accorderTexteL(q.l, q.Tf("%d machines Docker n'envoient pas encore le trafic de leurs conteneurs (nécessite l'agent %s) : %s.",
					n, versionAgentBP, strings.Join(premiers(m.DockerSansReseau, 5), ", ")))
			}
		}
	}
	d.Classements = []classementBP{k}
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
// 24 h et 7 j : heures précalculées (bande_passante_heures.go).
func (c *Console) mesuresBP(ctx context.Context, p periodeBP, t time.Time, fiches map[string]flotte.InfoMachine) *mesuresBP {
	cle := p.Cle
	c.cacheBP.mu.Lock()
	if e, ok := c.cacheBP.mesures[cle]; ok && t.Before(e.expire) {
		c.cacheBP.mu.Unlock()
		return e.m
	}
	c.cacheBP.mu.Unlock()
	m := c.lireMesuresBP(ctx, p, t, fiches, p.Duree >= 24*time.Hour)
	// Erreur (serveur occupé, requête annulée) : pas gardée en cache.
	if m.Erreur == "" && ctx.Err() == nil {
		c.cacheBP.mu.Lock()
		if c.cacheBP.mesures == nil || len(c.cacheBP.mesures) >= cacheBPMax {
			c.cacheBP.mesures = map[string]entreeMesuresBP{}
		}
		c.cacheBP.mesures[cle] = entreeMesuresBP{m: m, expire: t.Add(p.cache())}
		c.cacheBP.mu.Unlock()
	}
	return m
}

// lireMesuresBP : les quatre classements, sans cache. precalcul : heures
// précalculées et lecture directe du reste ; sinon tout en lecture directe
// sur la période (15 min et 1 h ; 24 h et 7 j avant le précalcul).
func (c *Console) lireMesuresBP(ctx context.Context, p periodeBP, t time.Time, fiches map[string]flotte.InfoMachine, precalcul bool) *mesuresBP {
	m := &mesuresBP{}
	var v *volumesBP
	var erreurs []string
	if precalcul {
		v, m.Calcul, erreurs = c.volumesPrecalculesBP(ctx, p, t)
	} else {
		v = nouveauxVolumesBP()
		erreurs = lireVolumesBP(ctx, c.lecteur, p.Volume, p.Fenetre, t, v.ajouter)
	}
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
	// Appareils du LAN (UniFi) : filaire ou Wi-Fi, point d'accès (en ce moment).
	details := map[string]string{}
	for _, e := range lire(exprBPUnifiInfo) {
		liaison := "Wi-Fi"
		if e.Etiquettes.Get("wired") == "true" {
			liaison = "filaire"
		}
		details[e.Etiquettes.Get("instance")+"|"+e.Etiquettes.Get("name")] = joindreBP(liaison, e.Etiquettes.Get("ap_name"))
	}
	// Un classement par genre (clé : instance|élément).
	par := [4]map[string]*conso{{}, {}, {}, {}}
	avecReseau := map[string]bool{}
	for k, x := range v.vol {
		inst := k.Instance
		var y conso
		switch k.Genre {
		case genreMachineBP:
			fi := fiches[inst]
			y = conso{Nom: inst, Instance: inst, Detail: joindreBP(fi.Site, fi.Env), Lien: "/machines/" + url.PathEscape(inst),
				Courbe: "/machines/" + url.PathEscape(inst) + "?periode=" + pq + "#r-reseau"}
		case genreInviteBP:
			id := k.Cle
			nt := v.noms[k]
			if nt[1] == "" {
				nt[1] = v.detail[k] // invité sans nom (assistant root absent)
			}
			nom, typ := nt[0], "VM"
			if nt[1] == "lxc" {
				typ = "LXC"
			}
			if nom == "" {
				nom = typ + " " + id
			}
			y = conso{Nom: nom, Instance: inst, Detail: typ + " " + id + " · " + inst,
				Courbe: "/dashboards/proxmox?node=" + url.QueryEscape(inst) + "&periode=" + pq + "#r-machines-virtuelles-et-conteneurs"}
			// Fiche : la machine mirador du même nom (agent dans la VM),
			// sinon celle du nœud.
			if _, ok := fiches[nom]; ok {
				y.Lien = "/machines/" + url.PathEscape(nom)
			} else {
				y.Lien = "/machines/" + url.PathEscape(inst)
			}
		case genreUnifiBP:
			y = conso{Nom: k.Cle, Instance: inst, Detail: details[inst+"|"+k.Cle], Courbe: "/dashboards/unifi?periode=" + pq + "#r-trafic"}
			if y.Detail == "" {
				y.Detail = "déconnecté"
			}
		case genreDockerBP:
			nom := k.Cle
			avecReseau[inst] = true
			y = conso{Nom: nom, Instance: inst, Detail: joindreBP(inst, v.detail[k]),
				Lien:   "/containers/" + url.PathEscape(inst) + "/" + url.PathEscape(nom),
				Courbe: "/dashboards/conteneur?instance=" + url.QueryEscape(inst) + "&name=" + url.QueryEscape(nom) + "&periode=" + pq + "#r-reseau"}
		default:
			continue
		}
		y.Recu, y.Envoye = x.Recu, x.Envoye
		par[k.Genre][inst+"|"+k.Cle] = &y
	}
	m.Machines, m.Invites = trierBP(par[genreMachineBP]), trierBP(par[genreInviteBP])
	m.Unifi, m.Docker = trierBP(par[genreUnifiBP]), trierBP(par[genreDockerBP])
	// Machines qui ont des conteneurs, sans leur réseau (agent ancien).
	for _, e := range lire(exprBPDockerMachines) {
		if inst := e.Etiquettes.Get("instance"); inst != "" && !avecReseau[inst] {
			m.DockerSansReseau = append(m.DockerSansReseau, inst)
		}
	}
	sort.Strings(m.DockerSansReseau)
	if len(erreurs) > 0 {
		m.Erreur = "lecture des métriques incomplète : " + erreurs[0]
	}
	return m
}

// sprintfBP : la durée PromQL mise dans l'expression (%s ou %[1]s).
func sprintfBP(expr, promql string) string {
	return strings.NewReplacer("%[1]s", promql, "%s", promql).Replace(expr)
}

// valeurBP : volume utilisable (ni NaN, ni infini, ni négatif).
func valeurBP(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 }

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

// bilanBP : trafic par adresse d'une période et d'un site (résumés
// NetFlow), gardé dureeCacheBP (25 s en 15 min). Lu aussi hors de l'onglet
// « Adresses IP », pour son nombre (une lecture SQLite par minute au plus).
func (c *Console) bilanBP(q *req, periode, site string, p periodeBP) (trafic.Bilan, error) {
	if c.opt.Trafic == nil {
		return trafic.Bilan{}, nil
	}
	cle := periode + "|" + site
	c.cacheBP.mu.Lock()
	e, ok := c.cacheBP.adresses[cle]
	c.cacheBP.mu.Unlock()
	if !ok || !q.t.Before(e.expire) {
		e.b, e.err = c.opt.Trafic.Lire(q.r.Context(), q.t, p.Duree, site, adressesBP)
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
	return e.b, e.err
}

// vueAdressesBP : onglet « Adresses IP » (résumés NetFlow).
func (c *Console) vueAdressesBP(q *req, d *donneesBP, f formatBP, v url.Values, b trafic.Bilan, err error) {
	ctx := q.r.Context()
	if c.opt.Trafic == nil {
		d.SansNetflow = true
		return
	}
	if err != nil {
		d.Erreur = q.Tf("lecture du trafic par adresse : %s", q.T(err.Error()))
		return
	}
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
	dest := accordSimple(len(b.Internet), "1 destination", strconv.Itoa(len(b.Internet))+" plus grosses destinations")
	if len(b.Internet) > 1 {
		dest = q.Tf("%d plus grosses destinations", len(b.Internet))
	}
	d.Cases = []caseBP{
		{Titre: q.T("Reçu d'Internet"), Valeur: f.texte(recu), Moyen: f.moyen(recu), Texte: dest + " · " + d.NomPeriode, Classe: "recu"},
		{Titre: q.T("Envoyé vers Internet"), Valeur: f.texte(envoye), Moyen: f.moyen(envoye), Texte: accorderTexteL(q.l, q.Tf("résumé NetFlow de %d pare-feu", b.Exportateurs)) + " · " + d.NomPeriode, Classe: "envoye"},
		{Titre: q.T("Plus grosse adresse du LAN"), Valeur: "—", Texte: q.T("aucune sur la période")},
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
		d.Cases[2].Texte = q.Tf("%d %% du LAN · %s", pctBP(float64(x.Total()), tot), f.texte(float64(x.Total())))
	}
	tableau := func(cl, titre, icone, genre string, ls []trafic.Ligne, vide string) classementBP {
		k := classementBP{Cle: cl, Titre: q.T(titre), Icone: icone, Genre: genre, N: len(ls), Tout: voir == cl, Vide: q.T(vide)}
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
				Recu: f.texte(float64(l.Recu)), Envoye: f.texte(float64(l.Envoye)), Total: f.texte(float64(l.Total())), Moyen: f.moyen(float64(l.Total())),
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
						x.Pays = libFlux(q.l, nomPaysOuCode(x.Pays))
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
