// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/ipam"
)

// Adresses IP (IPAM, demande du 08/12, maquette validée, SPEC § 158) :
//   - /ipam : chiffres, sous-réseaux et occupation, « À regarder »,
//     état des sources, recherche ;
//   - /ipam/subnet?p=… : plan du sous-réseau, liste filtrable, notes ;
//   - /settings/ipam : activer, sources, délais (administrateurs).
//
// Désactivé (défaut) : les deux pages répondent 404 et l'entrée du menu
// disparaît ; seuls les réglages restent (pour l'activer). Comptes en
// lecture : tout voir ; administrateurs : notes et réglages.

func (c *Console) routesIpam() {
	c.mux.HandleFunc("GET /ipam", c.lecture(c.pageIpam))
	c.mux.HandleFunc("GET /ipam/subnet", c.lecture(c.pageIpamReseau))
	c.mux.HandleFunc("POST /ipam/note", c.admin(c.postIpamNote))
	c.mux.HandleFunc("POST /ipam/reseau", c.admin(c.postIpamReseau))
	c.mux.HandleFunc("POST /ipam/dhcp", c.admin(c.postIpamDHCP))
	c.mux.HandleFunc("GET /settings/ipam", c.lecture(c.pageIpamReglages))
	c.mux.HandleFunc("POST /settings/ipam", c.admin(c.postIpamReglages))
}

// ipamActif : réglage gardé en mémoire (lu une fois, puis à chaque
// enregistrement) : l'entrée du menu est calculée à chaque page.
func (c *Console) ipamActif(ctx context.Context) bool {
	switch c.ipamCourant.Load() {
	case 1:
		return false
	case 2:
		return true
	}
	reg, err := ipam.Lire(ctx, c.db)
	if err != nil {
		return false // pas gardé : relu à la prochaine page
	}
	c.retenirIpam(reg.Actif)
	return reg.Actif
}

func (c *Console) retenirIpam(actif bool) {
	v := int32(1)
	if actif {
		v = 2
	}
	c.ipamCourant.Store(v)
}

// --- Page « Adresses IP » ---------------------------------------------------------------

type ligneReseauIpam struct {
	Prefixe, Lien, Nom, Site string
	IPv6                     bool
	Pct                      int
	Classe                   string // ok, attention, erreur (jauge)
	Utilisees                string // « 62 / 254 », « 38 vues »
	Libres                   string
	Inconnues, Conflits      int
	// Étendue Leazone (étape 2) : VLAN (0 : inconnu) et plage DHCP.
	VLAN int
	// VLANTrouve, VLANSaisi : sources, et à la main (SPEC § 447).
	VLANTrouve, VLANSaisi int
	DHCP                  string // « 192.168.10.100 à .199 »
	// Place : remplissage de cette plage (SPEC § 409) ; Total 0 : pas su.
	Place placeDHCP
	// Manuel : créé à la main (SPEC § 165), supprimable.
	Manuel bool
	// Type (SPEC § 229) : Genre (lan, dmz, internet ; vide : inconnu),
	// GenreTexte (« LAN »…), Choisi : à la main ; GenreAuto : deviné
	// (formulaire). Globale : préfixe public (2a01:…), le type y compte.
	Genre, GenreTexte, GenreAuto string
	Choisi, Globale              bool
}

// genresIpam : libellés des types de sous-réseau (SPEC § 229).
var genresIpam = []struct{ Cle, Texte string }{
	{ipam.GenreLAN, "LAN"}, {ipam.GenreDMZ, "DMZ"}, {ipam.GenreInternet, "Internet"},
}

// texteGenre : « LAN », « DMZ », « Internet », « inconnu ».
func texteGenre(lg i18n.Langue, g string) string {
	for _, x := range genresIpam {
		if x.Cle == g {
			return i18n.T(lg, x.Texte)
		}
	}
	return i18n.T(lg, "inconnu")
}

type ligneAdresseIpam struct {
	IP, Ancre, Nom, Machine, MAC, Iface, VuePar, Derniere, Note string
	// NomSaisi : nom saisi à la main (SPEC § 164) ; Remplace : une source
	// donne un autre nom, affiché à la place.
	NomSaisi                 string
	Remplace                 bool
	Conflit, Inconnue, Libre bool
	// Reseau : sous-réseau de l'adresse (liste « Toutes les adresses »).
	Reseau, ReseauLien string
	// Expo : privee, globale (IP publique d'un sous-réseau LAN : « IPv6
	// globale »), publique (« IP publique ») ; SPEC § 229. Colonne Réseau.
	Expo, ExpoTexte string
	// MachineConnue : la machine existe encore dans le parc (lien vers sa
	// fiche) ; sinon son nom seul, « (absente) ». SPEC § 182 (revue de
	// l'interface du 10/12) : liens morts vers nvr, proxy, pihole…
	MachineConnue bool
}

// ancreIP : identifiant HTML de la ligne d'une adresse (« a-192-168-1-5 »,
// « a-fd00--20 ») : lettres et chiffres gardés, le reste devient « - ».
func ancreIP(ip string) string {
	b := []byte("a-" + ip)
	for i := 2; i < len(b); i++ {
		if c := b[i]; !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			b[i] = '-'
		}
	}
	return string(b)
}

// ancresUniques : une même adresse peut figurer sur plusieurs lignes
// (plusieurs MAC, plusieurs sites) ; SPEC § 182 (revue de l'interface du
// 10/12) : identifiants en double (« a-fd00--20 »). La première ligne
// garde l'ancre simple (cible des liens « #a-… » du plan et de la liste
// de toutes les adresses), les suivantes reçoivent « -2 », « -3 »…
func ancresUniques(lignes []ligneAdresseIpam) {
	vues := make(map[string]bool, len(lignes))
	for i := range lignes {
		a := lignes[i].Ancre
		for n := 2; vues[a]; n++ {
			a = lignes[i].Ancre + "-" + strconv.Itoa(n)
		}
		vues[a] = true
		lignes[i].Ancre = a
	}
}

// machinesConnues : noms des machines du parc (fiche existante), plus le
// serveur lui-même (lien vers la page Santé).
func (c *Console) machinesConnues(ctx context.Context) map[string]bool {
	out := map[string]bool{instanceServeur: true}
	if ms, err := c.machines(ctx); err == nil {
		for _, m := range ms {
			out[m.Nom] = true
		}
	}
	return out
}

// groupeReseauxIpam : sous-réseaux d'un site (un tableau par site quand le
// parc en a plusieurs, retour du 08/12).
type groupeReseauxIpam struct {
	Site   string
	Lignes []ligneReseauIpam
}

// sourceIpam : une ligne du bloc « Sources ».
type sourceIpam struct {
	Classe, Etiquette, Texte, Detail string
}

type signalIpam struct {
	Classe, Etiquette, Texte, Lien string
}

type donneesIpam struct {
	Desactive bool
	// VLANNouveau : « ?vlan=30 » (lien « nommer » du schéma réseau, SPEC
	// § 255.7) : formulaire d'ajout ouvert, VLAN déjà rempli.
	VLANNouveau string
	Resume      ipam.Resume
	Reseaux     []ligneReseauIpam
	Groupes     []groupeReseauxIpam
	Sources     []sourceIpam
	Hors        int // adresses privées dans aucun sous-réseau connu
	Publiques   int // adresses publiques hors sous-réseau (VPS, hébergeurs)
	// ToutesPubliques : toutes les adresses publiques, même dans un
	// sous-réseau suivi (carte « Adresses publiques », retour du 08/12 :
	// « on ne trouve pas facilement les IP publiques »).
	ToutesPubliques int
	Signaux         []signalIpam
	Etat            ipam.Etat
	EtatDepuis      string
	Reglages        ipam.Reglages
	Sites           []string
	Site, Q         string
	Resultats       []ligneAdresseIpam
	Cherche         bool
	DHCP            *vueDHCP // serveurs DHCP qui répondent (SPEC § 409)
	Incomplet       bool     // une lecture a raté (SPEC § 468)
}

func (c *Console) pageIpam(q *req) {
	ctx, lectures := suivreLectures(q.r.Context())
	reg, err := ipam.Lire(ctx, c.db)
	if err != nil || !reg.Actif {
		c.rendreCode(q, http.StatusNotFound, "ipam", "IPAM", "ipam", donneesIpam{Desactive: true})
		return
	}
	d := donneesIpam{Reglages: reg, Etat: ipam.LireEtat(ctx, c.db)}
	if d.Etat.Le > 0 {
		d.EtatDepuis = q.V(depuis(d.Etat.Le * 1000))
	}
	d.Etat.Erreur = q.T(d.Etat.Erreur) // « agents : … ; UniFi : … »
	u := q.r.URL.Query()
	d.Site, d.Q = strings.TrimSpace(u.Get("site")), strings.TrimSpace(u.Get("q"))
	if v, err := strconv.Atoi(u.Get("vlan")); err == nil && v >= 1 && v <= 4094 {
		d.VLANNouveau = strconv.Itoa(v)
	}
	if len(d.Q) > 100 {
		d.Q = couperUTF8(d.Q, 100)
	}
	donnees, err := ipam.Charger(ctx, c.db, reg, q.t)
	if err != nil {
		c.journal.Error("adresses IP : lecture", "erreur", err)
		c.rendreCode(q, http.StatusServiceUnavailable, "ipam", "IPAM", "ipam", donneesIpam{})
		return
	}
	d.Sites = donnees.Sites()
	d.Resume = donnees.Resume()
	places := c.placesDHCP(ctx, q.t)
	for _, r := range donnees.Reseaux(d.Site) {
		l := ligneReseau(q.l, r)
		if l.DHCP != "" {
			l.Place = places[l.Prefixe]
		}
		d.Reseaux = append(d.Reseaux, l)
	}
	d.DHCP = c.dhcpDe(ctx, q)
	d.Incomplet = lectures.ratee.Load()
	d.Groupes = groupesReseaux(d.Reseaux)
	d.Sources = c.sourcesIpam(q, reg, d.Etat)
	d.Hors, d.Publiques = len(donnees.HorsReseau()), len(donnees.Publiques())
	for _, a := range donnees.Toutes() {
		// IPv6 globales du LAN à part (SPEC § 229) : pas « publiques ».
		if donnees.Exposition(a.IP) == ipam.ExpoPublique {
			d.ToutesPubliques++
		}
	}
	for _, s := range donnees.ARegarder() {
		x := signalIpam{Texte: q.T(s.Texte)}
		if s.Lien != "" {
			x.Lien = "/ipam/subnet?p=" + url.QueryEscape(s.Lien)
		}
		switch s.Genre {
		case "conflit":
			x.Classe, x.Etiquette = "erreur", "conflit"
		case "plein":
			x.Classe, x.Etiquette = "attention", "presque plein"
		default:
			x.Classe, x.Etiquette = "info", "changé"
		}
		d.Signaux = append(d.Signaux, x)
	}
	d.Signaux = append(signauxDHCP(q, d.DHCP, d.Reseaux), d.Signaux...)
	if d.Q != "" {
		d.Cherche = true
		connues := c.machinesConnues(ctx)
		for _, a := range donnees.Chercher(d.Q) {
			d.Resultats = append(d.Resultats, ligneAdresse(q.l, a, q.t, connues))
		}
		ancresUniques(d.Resultats)
	}
	c.rendre(q, "ipam", "IPAM", "ipam", d)
}

// groupesReseaux : un groupe par site (ordre : sites nommés par ordre
// alphabétique, puis « sans site ») ; un seul groupe sans titre si tous
// les sous-réseaux sont du même site.
func groupesReseaux(ls []ligneReseauIpam) []groupeReseauxIpam {
	par := map[string][]ligneReseauIpam{}
	var sites []string
	for _, l := range ls {
		if _, vu := par[l.Site]; !vu {
			sites = append(sites, l.Site)
		}
		par[l.Site] = append(par[l.Site], l)
	}
	if len(sites) <= 1 {
		return []groupeReseauxIpam{{Lignes: ls}}
	}
	slices.SortFunc(sites, func(a, b string) int {
		switch {
		case a == b:
			return 0
		case a == "":
			return 1
		case b == "":
			return -1
		}
		return strings.Compare(a, b)
	})
	out := make([]groupeReseauxIpam, 0, len(sites))
	for _, s := range sites {
		out = append(out, groupeReseauxIpam{Site: s, Lignes: par[s]})
	}
	return out
}

// sourcesIpam : état de chaque source (bloc « Sources »), dans la langue
// de la page. Leazone : état lu chez les collecteurs (up, cause d'échec).
func (c *Console) sourcesIpam(q *req, reg ipam.Reglages, e ipam.Etat) []sourceIpam {
	off := func(nom string) sourceIpam {
		return sourceIpam{Etiquette: q.T("pas activé"), Texte: q.T(nom)}
	}
	ok := func(texte, detail string) sourceIpam {
		return sourceIpam{Classe: "ok", Etiquette: q.T("ok"), Texte: accorderTexteL(q.l, texte), Detail: detail}
	}
	var out []sourceIpam
	if reg.Agents {
		d := ""
		if e.AvecMAC < e.Agents {
			d = accorderTexteL(q.l, q.Tf("%d sans préfixe ni MAC : agent à mettre à jour", e.Agents-e.AvecMAC))
		}
		out = append(out, ok(q.Tf("Agents : %d machine(s)", e.Agents), d))
	} else {
		out = append(out, off("Agents"))
	}
	if reg.UniFi {
		d := ""
		if e.UniFi > 0 && e.ClientsUniFi == 0 {
			d = q.T("aucun client : collecteur d'avant la 0.6.51 ?")
		} else if e.ConnusUniFi > 0 {
			// SPEC § 187 : noms saisis dans UniFi, connectés ou non.
			d = q.Tf("%d nom(s) d'appareils connus, même hors ligne", e.ConnusUniFi)
		}
		out = append(out, ok(q.Tf("UniFi : %d équipement(s), %d client(s)", e.UniFi, e.ClientsUniFi), d))
	} else {
		out = append(out, off("UniFi"))
	}
	if reg.Leazone {
		s := ok(q.Tf("Leazone (DHCP) : %d étendue(s), baux : %d", e.Etendues, e.Baux), "")
		// VLAN lus dans Leazone (SPEC § 166) : réseaux nommés même sans
		// étendue DHCP (collecteur 0.6.52 et plus).
		if e.VLANs > 0 {
			s.Detail = accorderTexteL(q.l, q.Tf("%d réseau(x) de VLAN", e.VLANs))
		}
		up := c.parEtiquette(q.r.Context(), `max by (instance) (last_over_time(up{job="leazone"}[35m]))`, q.t, "instance")
		var ko []string
		for inst, v := range up {
			if v < 1 {
				ko = append(ko, inst)
			}
		}
		switch {
		case len(up) == 0:
			s = sourceIpam{Etiquette: q.T("pas réglé"), Texte: q.T("Leazone (DHCP) : aucun serveur déclaré sur un collecteur")}
		case len(ko) > 0:
			slices.Sort(ko)
			motifs := c.parEtiquette(q.r.Context(), `max by (motif) (last_over_time(mirador_releve_erreur{job="leazone", instance=`+strconv.Quote(ko[0])+`}[35m]))`, q.t, "motif")
			s.Classe, s.Etiquette = "erreur", q.T("en échec")
			s.Detail = ko[0] + q.T(" : ") + q.T(texteMotif(motifs))
		}
		out = append(out, s)
	} else {
		out = append(out, off("Leazone (DHCP)"))
	}
	if reg.Voisins {
		d := ""
		if n := len(reg.VoisinsExclus); n > 0 {
			d = accorderTexteL(q.l, q.Tf("%d machine(s) exclue(s)", n))
		}
		out = append(out, ok(q.Tf("Voisins (ARP / NDP) : %d vu(s)", e.Voisins), d))
	} else {
		out = append(out, off("Voisins (ARP / NDP)"))
	}
	if reg.Ping {
		out = append(out, ok(q.Tf("Scan ping : %d adresse(s) répondent", e.Ping),
			accorderTexteL(q.l, q.Tf("%d sous-réseau(x), toutes les %d h", len(reg.PingReseaux), reg.PingHeures))))
	} else {
		out = append(out, off("Scan ping"))
	}
	return out
}

func ligneReseau(lg i18n.Langue, r ipam.Reseau) ligneReseauIpam {
	l := ligneReseauIpam{Prefixe: r.Prefixe.String(), Lien: "/ipam/subnet?p=" + url.QueryEscape(r.Prefixe.String()),
		Nom: r.Nom, Site: r.Site, IPv6: r.Taille < 0, Pct: r.Pct, Libres: strings.Replace(r.PremieresLibres, " à ", i18n.T(lg, " à "), 1),
		Inconnues: r.Inconnues, Conflits: r.Conflits, VLAN: r.VLAN, VLANTrouve: r.VLANTrouve, VLANSaisi: r.VLANSaisi, Manuel: r.Manuel,
		Genre: r.GenreEffectif(), GenreTexte: texteGenre(lg, r.GenreEffectif()), GenreAuto: texteGenre(lg, r.GenreAuto),
		Choisi: r.Genre != "", Globale: !ipam.Privee(r.Prefixe.Addr())}
	if r.DHCPDebut != "" {
		l.DHCP = r.DHCPDebut + i18n.T(lg, " à ") + finCourte(r.DHCPDebut, r.DHCPFin)
	}
	switch {
	case r.Taille < 0:
		l.Utilisees = accorderTexteL(lg, i18n.Tf(lg, "%d vue(s)", r.Utilisees))
	default:
		l.Utilisees = strconv.Itoa(r.Utilisees) + " / " + strconv.Itoa(r.Taille)
	}
	switch {
	case r.Plein:
		l.Classe = "erreur"
	case r.Pct >= 75:
		l.Classe = "attention"
	default:
		l.Classe = "ok"
	}
	return l
}

// finCourte : fin d'une plage, réduite à « .199 » quand elle est dans le même
// /24 que le début, comme les premières adresses libres (SPEC § 568).
func finCourte(debut, fin string) string {
	i := strings.LastIndexByte(debut, '.')
	if i > 0 && strings.HasPrefix(fin, debut[:i+1]) && !strings.Contains(fin[i+1:], ".") {
		return fin[i:]
	}
	return fin
}

// vuePar : sources d'une adresse, en clair (langue l).
func vuePar(l i18n.Langue, s int) string {
	var p []string
	if s&ipam.SourceAgent != 0 {
		p = append(p, i18n.T(l, "agent"))
	}
	if s&ipam.SourceUniFi != 0 {
		p = append(p, i18n.T(l, "UniFi (appareil)"))
	}
	if s&ipam.SourceDHCP != 0 {
		p = append(p, i18n.T(l, "bail DHCP"))
	}
	if s&ipam.SourceVoisin != 0 {
		p = append(p, i18n.T(l, "voisin (ARP)"))
	}
	if s&ipam.SourcePing != 0 {
		p = append(p, i18n.T(l, "ping"))
	}
	return strings.Join(p, ", ")
}

func ligneAdresse(lg i18n.Langue, a ipam.Adresse, t time.Time, connues map[string]bool) ligneAdresseIpam {
	l := ligneAdresseIpam{IP: a.IP.String(), Ancre: ancreIP(a.IP.String()), MachineConnue: connues[a.Machine],
		Nom: a.Nom, Machine: a.Machine, MAC: a.MAC, Iface: a.Iface, VuePar: vuePar(lg, a.Sources), Note: a.Note,
		NomSaisi: a.NomSaisi, Remplace: a.NomSaisi != "" && a.NomTrouve != "" && a.NomTrouve != a.NomSaisi,
		Conflit: a.Conflit, Inconnue: a.Inconnue(), Libre: a.Libre}
	if t.Sub(a.Derniere) < 10*time.Minute {
		l.Derniere = i18n.Valeur(lg, "à l'instant")
	} else {
		l.Derniere = i18n.Valeur(lg, depuis(a.Derniere.UnixMilli()))
	}
	return l
}

// --- Page d'un sous-réseau ----------------------------------------------------------

// celluleIpam : une case du plan (IPv4, /22 à /30).
type celluleIpam struct {
	Classe, Titre, Lien string
}

type donneesIpamReseau struct {
	Prefixe, Nom, NomTrouve, Note, Site string
	Autres                              bool // « adresses hors sous-réseau » ou publiques
	Publiques                           bool // adresses publiques (VPS)
	IPv6                                bool
	Reseau                              ligneReseauIpam
	Cellules                            []celluleIpam
	SansPlan                            string // pourquoi il n'y a pas de plan
	Filtres                             []lienPeriode
	Filtre                              string
	Lignes                              []ligneAdresseIpam
	Libres                              []string // plages libres (filtre « libres »)
	Total                               int
	Page, Pages                         int
	Precedente, Suivante                string
	Retour                              string // adresse de cette page (retour après une note)
	// Toutes : liste de toutes les adresses (p=toutes), avec la colonne
	// « Réseau » et deux filtres de plus : source et VLAN.
	Toutes             bool
	Source, VLAN, Type string // Type : « privees », « publiques » ou vide
	ChoixSources       []choixIpam
	ChoixTypes         []choixIpam
	ChoixVLAN          []choixIpam
	// ChoixGenres : type du sous-réseau (SPEC § 229), formulaire admin.
	ChoixGenres []choixIpam
}

// sourcesFiltre : filtre « Vue par » de la liste de toutes les adresses.
var sourcesFiltre = []struct {
	Cle, Texte string
	Bit        int
}{
	{"agent", "agent", ipam.SourceAgent}, {"unifi", "UniFi", ipam.SourceUniFi}, {"dhcp", "bail DHCP", ipam.SourceDHCP},
	{"voisin", "voisin (ARP)", ipam.SourceVoisin}, {"ping", "ping", ipam.SourcePing},
}

var filtresIpam = []struct{ Cle, Texte string }{
	{"", "Toutes"}, {"inconnues", "Inconnues"}, {"conflits", "Conflits"}, {"anciennes", "Pas vues depuis 7 j"}, {"libres", "Libres"},
}

func (c *Console) pageIpamReseau(q *req) {
	ctx := q.r.Context()
	reg, err := ipam.Lire(ctx, c.db)
	if err != nil || !reg.Actif {
		c.rendreCode(q, http.StatusNotFound, "ipam", "IPAM", "ipam", donneesIpam{Desactive: true})
		return
	}
	u := q.r.URL.Query()
	d := donneesIpamReseau{Filtre: u.Get("f")}
	var as []ipam.Adresse
	var prefixe netip.Prefix
	var donneesToutes *ipam.Donnees
	if u.Get("p") == "toutes" {
		donnees, err := ipam.Charger(ctx, c.db, reg, q.t)
		if err != nil {
			c.retour(q, "/ipam", err, "")
			return
		}
		donneesToutes = donnees
		d.Toutes, d.Autres, d.Prefixe, d.Nom = true, true, "toutes", q.T("Toutes les adresses")
		d.Source, d.VLAN, d.Type = u.Get("src"), u.Get("vlan"), u.Get("type")
		for _, x := range []choixIpam{{Valeur: "privees", Nom: q.T("Privées")}, {Valeur: "globales", Nom: q.T("IPv6 globales du LAN")}, {Valeur: "publiques", Nom: q.T("Publiques")}} {
			x.Coche = x.Valeur == d.Type
			d.ChoixTypes = append(d.ChoixTypes, x)
		}
		vlans := map[int]bool{}
		for _, r := range donnees.Reseaux("") {
			if r.VLAN > 0 {
				vlans[r.VLAN] = true
			}
		}
		for _, v := range slices.Sorted(maps.Keys(vlans)) {
			x := strconv.Itoa(v)
			d.ChoixVLAN = append(d.ChoixVLAN, choixIpam{Valeur: x, Nom: q.Tf("VLAN %d", v), Coche: x == d.VLAN})
		}
		for _, s := range sourcesFiltre {
			d.ChoixSources = append(d.ChoixSources, choixIpam{Valeur: s.Cle, Nom: q.T(s.Texte), Coche: s.Cle == d.Source})
		}
		for _, a := range donnees.Toutes() {
			if garderToutes(a, d.Source, d.VLAN, d.Type, donnees) {
				as = append(as, a)
			}
		}
	} else if p := u.Get("p"); p == "autres" || p == "publiques" {
		d.Autres, d.Publiques, d.Prefixe, d.Nom = true, p == "publiques", p, q.T("Adresses hors sous-réseau")
		if d.Publiques {
			d.Nom = q.T("Adresses publiques")
		}
		donnees, err := ipam.Charger(ctx, c.db, reg, q.t)
		if err != nil {
			c.retour(q, "/ipam", err, "")
			return
		}
		as = donnees.HorsReseau()
		if d.Publiques {
			as = donnees.Publiques()
		}
	} else {
		p, err := netip.ParsePrefix(u.Get("p"))
		if err != nil {
			c.rendreCode(q, http.StatusNotFound, "introuvable", "Introuvable", "ipam", nil)
			return
		}
		det, err := ipam.LireDetail(ctx, c.db, reg, p, q.t)
		if errors.Is(err, ipam.ErrInconnu) {
			c.rendreCode(q, http.StatusNotFound, "introuvable", "Introuvable", "ipam", nil)
			return
		}
		if err != nil {
			c.retour(q, "/ipam", err, "")
			return
		}
		prefixe, as = p, det.Adresses
		d.Prefixe, d.Nom, d.NomTrouve, d.Note, d.Site = p.String(), det.Nom, det.NomTrouve, det.Note, det.Site
		d.IPv6, d.Reseau = !p.Addr().Is4(), ligneReseau(q.l, det.Reseau)
		d.Cellules, d.SansPlan = plan(q.l, p, as)
		for _, g := range genresIpam {
			d.ChoixGenres = append(d.ChoixGenres, choixIpam{Valeur: g.Cle, Nom: q.T(g.Texte), Coche: g.Cle == det.Genre})
		}
	}
	base := url.Values{"p": {d.Prefixe}}
	if d.Source != "" {
		base.Set("src", d.Source)
	}
	if d.VLAN != "" {
		base.Set("vlan", d.VLAN)
	}
	if d.Type != "" {
		base.Set("type", d.Type)
	}
	for _, f := range filtresIpam {
		if f.Cle == "libres" && (d.Autres || d.IPv6) {
			continue
		}
		v := url.Values{"p": {d.Prefixe}}
		for _, k := range []string{"src", "vlan", "type"} {
			if x := base.Get(k); x != "" {
				v.Set(k, x)
			}
		}
		if f.Cle != "" {
			v.Set("f", f.Cle)
		}
		d.Filtres = append(d.Filtres, lienPeriode{Texte: q.T(f.Texte), URL: "/ipam/subnet?" + v.Encode(), Actif: f.Cle == d.Filtre})
	}
	if d.Filtre != "" {
		base.Set("f", d.Filtre)
	}
	d.Retour = "/ipam/subnet?" + base.Encode()
	if d.Filtre == "libres" && prefixe.IsValid() {
		d.Libres = plagesLibres(prefixe, as, 50)
		for i, x := range d.Libres {
			d.Libres[i] = strings.Replace(x, " à ", q.T(" à "), 1)
		}
		liensPlan(d.Cellules, nil, as, d.Prefixe)
		c.rendre(q, "ipam-reseau", premierNonVide(d.Nom, d.Prefixe), "ipam", d)
		return
	}
	var gardees []ipam.Adresse
	for _, a := range as {
		garder := true
		switch d.Filtre {
		case "inconnues":
			garder = a.Inconnue() && !a.Libre
		case "conflits":
			garder = a.Conflit
		case "anciennes":
			garder = q.t.Sub(a.Derniere) > 7*24*time.Hour
		}
		if garder {
			gardees = append(gardees, a)
		}
	}
	d.Total = len(gardees)
	d.Pages = max(1, (d.Total+ipam.ParPage-1)/ipam.ParPage)
	d.Page, _ = strconv.Atoi(u.Get("page"))
	d.Page = min(max(d.Page, 1), d.Pages)
	debut := (d.Page - 1) * ipam.ParPage
	connues := c.machinesConnues(ctx)
	for _, a := range gardees[debut:min(d.Total, debut+ipam.ParPage)] {
		l := ligneAdresse(q.l, a, q.t, connues)
		if donneesToutes != nil {
			if r, ok := donneesToutes.ReseauDe(a.IP); ok {
				// Ancre simple : la première ligne de cette adresse sur la
				// page du sous-réseau (avant ancresUniques).
				l.Reseau, l.ReseauLien = r.Prefixe.String(), "/ipam/subnet?p="+url.QueryEscape(r.Prefixe.String())+"#"+l.Ancre
			}
			l.Expo = donneesToutes.Exposition(a.IP)
			switch {
			case l.Expo == ipam.ExpoGlobale && a.IP.Is6():
				l.ExpoTexte = q.T("IPv6 globale")
			case l.Expo == ipam.ExpoGlobale:
				l.ExpoTexte = q.T("IP publique (LAN)")
			case l.Expo == ipam.ExpoPublique:
				l.ExpoTexte = q.T("IP publique")
			}
		}
		d.Lignes = append(d.Lignes, l)
	}
	ancresUniques(d.Lignes)
	liensPlan(d.Cellules, d.Lignes, as, d.Prefixe)
	if d.Page > 1 {
		base.Set("page", strconv.Itoa(d.Page-1))
		d.Precedente = "/ipam/subnet?" + base.Encode()
	}
	if d.Page < d.Pages {
		base.Set("page", strconv.Itoa(d.Page+1))
		d.Suivante = "/ipam/subnet?" + base.Encode()
	}
	c.rendre(q, "ipam-reseau", premierNonVide(d.Nom, d.Prefixe), "ipam", d)
}

// garderToutes : filtres « source », « VLAN » et « type » (privées,
// IPv6 globales du LAN, publiques : SPEC § 229) de la liste de toutes les
// adresses (valeurs inconnues : pas de filtre).
func garderToutes(a ipam.Adresse, source, vlan, typ string, d *ipam.Donnees) bool {
	types := map[string]string{"privees": ipam.ExpoPrivee, "globales": ipam.ExpoGlobale, "publiques": ipam.ExpoPublique}
	if e, ok := types[typ]; ok && d.Exposition(a.IP) != e {
		return false
	}
	for _, s := range sourcesFiltre {
		if s.Cle == source && a.Sources&s.Bit == 0 {
			return false
		}
	}
	if v, err := strconv.Atoi(vlan); err == nil && v > 0 {
		r, ok := d.ReseauDe(a.IP)
		return ok && r.VLAN == v
	}
	return true
}

// plan : une case par adresse d'un sous-réseau IPv4 de /22 à /30 (1 024
// cases au plus). Textes dans la langue l.
func plan(l i18n.Langue, p netip.Prefix, as []ipam.Adresse) ([]celluleIpam, string) {
	if !p.Addr().Is4() {
		return nil, i18n.T(l, "Pas de plan pour un réseau IPv6 (trop d'adresses) : la liste montre celles qui ont été vues.")
	}
	if p.Bits() < 22 {
		return nil, i18n.T(l, "Pas de plan au-dessus de 1 024 adresses : la liste montre celles qui ont été vues.")
	}
	sep := i18n.T(l, " : ")
	libre, reseau, conflitT, inconnu := i18n.T(l, "libre"), i18n.T(l, "réseau / diffusion"), i18n.T(l, "conflit"), i18n.T(l, "inconnu")
	etat := map[netip.Addr]ipam.Adresse{}
	conflit := map[netip.Addr]bool{}
	for _, a := range as {
		if a.Conflit {
			conflit[a.IP] = true
		}
		if e, ok := etat[a.IP]; !ok || a.Derniere.After(e.Derniere) {
			etat[a.IP] = a
		}
	}
	p = p.Masked()
	n := 1 << (32 - p.Bits())
	out := make([]celluleIpam, 0, n)
	a := p.Addr()
	for i := 0; i < n; i, a = i+1, a.Next() {
		cl := celluleIpam{Titre: a.String() + sep + libre}
		switch e, vu := etat[a]; {
		case p.Bits() <= 30 && (i == 0 || i == n-1):
			cl.Classe, cl.Titre = "r", a.String()+sep+reseau
		case conflit[a]:
			cl.Classe, cl.Titre = "x", a.String()+sep+conflitT
		case vu && !e.Libre && e.Machine != "":
			cl.Classe, cl.Titre = "m", a.String()+sep+e.Machine
		case vu && !e.Libre && e.Nom != "":
			cl.Classe, cl.Titre = "c", a.String()+sep+e.Nom
		case vu && !e.Libre:
			cl.Classe, cl.Titre = "v", a.String()+sep+inconnu
		}
		if _, vu := etat[a]; vu {
			cl.Lien = "#" + ancreIP(a.String())
		}
		out = append(out, cl)
	}
	return out, ""
}

// liensPlan : une case dont la ligne n'est pas montrée (filtre, autre page de
// la liste) mène à la page de la liste complète où elle se trouve.
func liensPlan(cs []celluleIpam, montrees []ligneAdresseIpam, as []ipam.Adresse, prefixe string) {
	la := make(map[string]bool, len(montrees))
	for _, l := range montrees {
		la["#"+l.Ancre] = true
	}
	page := map[string]int{}
	for i, a := range as {
		if k := "#" + ancreIP(a.IP.String()); page[k] == 0 {
			page[k] = 1 + i/ipam.ParPage
		}
	}
	for i := range cs {
		if l := cs[i].Lien; l != "" && !la[l] {
			v := url.Values{"p": {prefixe}}
			if n := page[l]; n > 1 {
				v.Set("page", strconv.Itoa(n))
			}
			cs[i].Lien = "/ipam/subnet?" + v.Encode() + l
		}
	}
}

// plagesLibres : plages d'adresses libres (« 192.168.10.63 à .99 (37) »),
// n au plus.
//
// Calcul fait sur les adresses prises, triées : le coût dépend du nombre
// d'adresses connues, pas de la taille du réseau (SPEC § 181, revue du
// 10/12 : avant, un /8 demandé par un compte en lecture parcourait
// 16 millions d'adresses, ~0,4 s de CPU par requête).
func plagesLibres(p netip.Prefix, as []ipam.Adresse, n int) []string {
	if !p.Addr().Is4() || n <= 0 {
		return nil
	}
	p = p.Masked()
	// Bornes en nombres (uint64 : pas de débordement, même pour /0).
	premiere := uint64(ipv4Nombre(p.Addr()))
	derniere := premiere + 1<<(32-p.Bits()) - 1
	if p.Bits() <= 30 {
		premiere, derniere = premiere+1, derniere-1 // sans réseau ni diffusion
	}
	var prises []uint64
	for _, a := range as {
		if a.Libre || !a.IP.Is4() {
			continue
		}
		if x := uint64(ipv4Nombre(a.IP)); x >= premiere && x <= derniere {
			prises = append(prises, x)
		}
	}
	slices.Sort(prises)
	prises = slices.Compact(prises)
	var out []string
	ajouter := func(de, a uint64) {
		if de == a {
			out = append(out, ipv4Adresse(de).String())
			return
		}
		out = append(out, ipv4Adresse(de).String()+" à "+ipv4Adresse(a).String()+" ("+strconv.FormatUint(a-de+1, 10)+")")
	}
	suivante := premiere // première adresse pas encore examinée
	for _, x := range prises {
		if len(out) >= n {
			return out
		}
		if x > suivante {
			ajouter(suivante, x-1)
		}
		suivante = x + 1
	}
	if len(out) < n && suivante <= derniere {
		ajouter(suivante, derniere)
	}
	return out
}

// ipv4Nombre, ipv4Adresse : adresse IPv4 ↔ nombre sur 32 bits.
func ipv4Nombre(a netip.Addr) uint32 {
	b := a.As4()
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

func ipv4Adresse(x uint64) netip.Addr {
	return netip.AddrFrom4([4]byte{byte(x >> 24), byte(x >> 16), byte(x >> 8), byte(x)}) // #nosec G115 -- coupe voulue : un octet de l'adresse sur 32 bits
}

// --- Notes ------------------------------------------------------------------------------

func (c *Console) postIpamNote(q *req) {
	f := champs{q}
	retour := f.texte("retour")
	if !strings.HasPrefix(retour, "/ipam") || strings.HasPrefix(retour, "//") || strings.ContainsAny(retour, "\\\r\n") {
		retour = "/ipam"
	}
	ctx := q.r.Context()
	if !ipam.Actif(ctx, c.db) {
		c.retour(q, "/settings/ipam", errors.New("adresses IP désactivées"), "")
		return
	}
	cle, err := ipam.CleNote(f.texte("genre"), f.texte("valeur"))
	if err != nil {
		c.retour(q, retour, err, "")
		return
	}
	note, err := ipam.NettoyerNote(f.texte("note"))
	if err != nil {
		c.retour(q, retour, err, "")
		return
	}
	// Nom saisi à la main d'une adresse (SPEC § 164) : rangé comme une
	// note (clé « n: »), 64 caractères au plus comme les noms des sources.
	nom := strings.HasPrefix(cle, "n:")
	if nom && utf8.RuneCountInString(note) > ipam.NomMax {
		c.retour(q, retour, errors.New("nom : 64 caractères au plus"), "")
		return
	}
	action, fait, inchange := "ipam_note", "note enregistrée", "note inchangée"
	if nom {
		action, fait, inchange = "ipam_nom", "nom enregistré", "nom inchangé"
	}
	avant := ipam.LireNote(ctx, c.db, cle) // avant la transaction (une seule connexion)
	if avant == note {
		c.retour(q, retour, nil, inchange)
		return
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err == nil {
		err = errors.Join(ipam.EcrireNote(ctx, tx, cle, note, q.qui(), q.t),
			Auditer(ctx, tx, q.qui(), action, cle, avant, note, q.ip.String(), q.t))
		if err == nil {
			err = tx.Commit()
		} else {
			_ = tx.Rollback()
		}
	}
	c.retour(q, retour, err, fait)
}

// --- Sous-réseau créé à la main (SPEC § 165) ------------------------------------------

// postIpamReseau : créer un sous-réseau (VLAN) qu'aucune source ne trouve,
// ou supprimer un sous-réseau créé à la main. Administrateurs, audité.
func (c *Console) postIpamReseau(q *req) {
	f := champs{q}
	ctx := q.r.Context()
	if !ipam.Actif(ctx, c.db) {
		c.retour(q, "/settings/ipam", errors.New("adresses IP désactivées"), "")
		return
	}
	if f.texte("action") == "supprimer" {
		p, err := netip.ParsePrefix(f.texte("prefixe"))
		if err != nil {
			c.retour(q, "/ipam", errors.New("sous-réseau attendu"), "")
			return
		}
		tx, err := c.db.BeginTx(ctx, nil)
		if err == nil {
			err = errors.Join(ipam.SupprimerReseau(ctx, tx, p),
				Auditer(ctx, tx, q.qui(), "ipam_reseau_supprime", p.String(), p.String(), "", q.ip.String(), q.t))
			if err == nil {
				err = tx.Commit()
			} else {
				_ = tx.Rollback()
			}
		}
		if err != nil {
			c.retour(q, "/ipam/subnet?p="+url.QueryEscape(p.String()), err, "")
			return
		}
		c.retour(q, "/ipam", nil, "sous-réseau supprimé")
		return
	}
	if f.texte("action") == "vlan" {
		c.postIpamVLAN(q, f)
		return
	}
	if f.texte("action") == "genre" {
		c.postIpamGenre(q, f)
		return
	}
	// Champs « reseau_* » du formulaire (gardés après un refus, SPEC
	// § 230.3) ; les anciens noms restent lus.
	champ := func(nom string) string {
		if v := f.texte("reseau_" + nom); v != "" {
			return v
		}
		return f.texte(nom)
	}
	n, err := ipam.LireNouveauReseau(champ("prefixe"), champ("nom"), champ("vlan"), champ("site"))
	if err != nil {
		c.retour(q, "/ipam#ajout-reseau", err, "")
		return
	}
	var machines int
	if err := c.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM machines`).Scan(&machines); err != nil {
		c.retour(q, "/ipam", err, "")
		return
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err == nil {
		apres := n.Prefixe.String() + " " + n.Nom
		if n.VLAN > 0 {
			apres += " (VLAN " + strconv.Itoa(n.VLAN) + ")"
		}
		err = errors.Join(ipam.CreerReseau(ctx, tx, n, ipam.LimitesPour(machines).Reseaux, q.qui(), q.t),
			Auditer(ctx, tx, q.qui(), "ipam_reseau_cree", n.Prefixe.String(), "", strings.TrimSpace(apres), q.ip.String(), q.t))
		if err == nil {
			err = tx.Commit()
		} else {
			_ = tx.Rollback()
		}
	}
	if err != nil {
		c.retour(q, "/ipam#ajout-reseau", err, "")
		return
	}
	c.retour(q, "/ipam/subnet?p="+url.QueryEscape(n.Prefixe.String()), nil, "sous-réseau créé")
}

// postIpamGenre : type d'un sous-réseau choisi à la main (SPEC § 229) ;
// vide : automatique. Audit dans la même transaction.
func (c *Console) postIpamGenre(q *req, f champs) {
	ctx := q.r.Context()
	p, err := netip.ParsePrefix(f.texte("prefixe"))
	if err != nil || p != p.Masked() {
		c.retour(q, "/ipam", errors.New("sous-réseau attendu"), "")
		return
	}
	retour := "/ipam/subnet?p=" + url.QueryEscape(p.String())
	genre := f.texte("genre")
	if !ipam.GenreValide(genre) {
		c.retour(q, retour, ipam.ErrGenre, "")
		return
	}
	// Sous-réseau inconnu de l'IPAM : refusé (revue du 16/12, SPEC § 230.2 :
	// sinon une ligne sans page restait en base et s'appliquait plus tard).
	var connu int
	_ = c.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ipam_reseaux WHERE prefixe = ?`, p.String()).Scan(&connu)
	if connu == 0 && genre != "" {
		c.retour(q, "/ipam", errors.New("sous-réseau inconnu de l'IPAM"), "")
		return
	}
	var avant string
	_ = c.db.QueryRowContext(ctx, `SELECT genre FROM ipam_genres WHERE prefixe = ?`, p.String()).Scan(&avant)
	if avant == genre {
		c.retour(q, retour, nil, "type inchangé")
		return
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err == nil {
		err = errors.Join(ipam.EcrireGenre(ctx, tx, p, genre, q.qui(), q.t),
			Auditer(ctx, tx, q.qui(), "ipam_reseau_type", p.String(), avant, genre, q.ip.String(), q.t))
		if err == nil {
			err = tx.Commit()
		} else {
			_ = tx.Rollback()
		}
	}
	if err != nil {
		c.retour(q, retour, err, "")
		return
	}
	c.retour(q, retour, nil, "type enregistré")
}

// postIpamVLAN : numéro de VLAN d'un sous-réseau saisi à la main (SPEC
// § 447) ; vide : celui des sources. Audité.
func (c *Console) postIpamVLAN(q *req, f champs) {
	ctx := q.r.Context()
	p, err := netip.ParsePrefix(f.texte("prefixe"))
	if err != nil || p != p.Masked() {
		c.retour(q, "/ipam", errors.New("sous-réseau attendu"), "")
		return
	}
	retour := "/ipam/subnet?p=" + url.QueryEscape(p.String())
	vlan, err := ipam.LireVLAN(f.texte("vlan"))
	if err != nil {
		c.retour(q, retour, err, "")
		return
	}
	var connu, avant int
	_ = c.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ipam_reseaux WHERE prefixe = ?`, p.String()).Scan(&connu)
	if connu == 0 && vlan != 0 {
		c.retour(q, "/ipam", errors.New("sous-réseau inconnu de l'IPAM"), "")
		return
	}
	_ = c.db.QueryRowContext(ctx, `SELECT vlan FROM ipam_vlans WHERE prefixe = ?`, p.String()).Scan(&avant)
	if avant == vlan {
		c.retour(q, retour, nil, "VLAN inchangé")
		return
	}
	texte := func(v int) string {
		if v == 0 {
			return ""
		}
		return strconv.Itoa(v)
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err == nil {
		err = errors.Join(ipam.EcrireVLAN(ctx, tx, p, vlan, q.qui(), q.t),
			Auditer(ctx, tx, q.qui(), "ipam_reseau_vlan", p.String(), texte(avant), texte(vlan), q.ip.String(), q.t))
		if err == nil {
			err = tx.Commit()
		} else {
			_ = tx.Rollback()
		}
	}
	if err != nil {
		c.retour(q, retour, err, "")
		return
	}
	c.retour(q, retour, nil, "VLAN enregistré")
}

// --- Réglages ---------------------------------------------------------------------------

type donneesIpamReglages struct {
	ipam.Reglages
	Etat       ipam.Etat
	EtatDepuis string
	// Étape 2 : machines qui lisent leurs voisins, sous-réseaux du scan
	// ping (choix cochés).
	Machines          []choixIpam
	MachinesCochees   int
	ReseauxPing       []choixIpam
	ReseauxPingCoches int
}

// choixIpam : une case à cocher (machine ou sous-réseau).
type choixIpam struct {
	Valeur, Nom string
	Coche       bool
}

// machinesAvecAgent : machines approuvées qui ont un agent (agents et
// collecteurs ; pas les équipements relevés par un collecteur).
func machinesAvecAgent(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT nom FROM machines WHERE statut = 'approuvee'
		AND id NOT IN (SELECT machine_id FROM equipements_collecteur) ORDER BY nom`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // lecture seule
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// reseauxPingPossibles : sous-réseaux IPv4 connus de /20 à /30 (ceux que le
// scan ping accepte), avec leur nom.
func reseauxPingPossibles(ctx context.Context, db *sql.DB) ([]choixIpam, error) {
	rows, err := db.QueryContext(ctx, `SELECT prefixe, nom FROM ipam_reseaux ORDER BY debut`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // lecture seule
	var out []choixIpam
	for rows.Next() {
		var c choixIpam
		if err := rows.Scan(&c.Valeur, &c.Nom); err != nil {
			return nil, err
		}
		if p, err := netip.ParsePrefix(c.Valeur); err == nil && p.Addr().Is4() && p.Bits() >= ipam.PingBitsMin && p.Bits() <= 30 {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

func (c *Console) pageIpamReglages(q *req) {
	ctx := q.r.Context()
	reg, err := ipam.Lire(ctx, c.db)
	if err != nil {
		c.flash(q, "", err.Error())
	}
	d := donneesIpamReglages{Reglages: reg, Etat: ipam.LireEtat(ctx, c.db)}
	if d.Etat.Le > 0 {
		d.EtatDepuis = q.V(depuis(d.Etat.Le * 1000))
	}
	d.Etat.Erreur = q.T(d.Etat.Erreur)
	machines, err := machinesAvecAgent(ctx, c.db)
	if err != nil {
		c.flash(q, "", err.Error())
	}
	exclus := map[string]bool{}
	for _, m := range reg.VoisinsExclus {
		exclus[m] = true
	}
	for _, m := range machines {
		d.Machines = append(d.Machines, choixIpam{Valeur: m, Nom: m, Coche: !exclus[m]})
		if !exclus[m] {
			d.MachinesCochees++
		}
	}
	coches := map[string]bool{}
	for _, p := range reg.PingReseaux {
		coches[p] = true
	}
	possibles, err := reseauxPingPossibles(ctx, c.db)
	if err != nil {
		c.flash(q, "", err.Error())
	}
	for _, r := range possibles {
		r.Coche = coches[r.Valeur]
		delete(coches, r.Valeur)
		d.ReseauxPing = append(d.ReseauxPing, r)
	}
	for p := range coches { // coché mais plus vu : reste affiché (décochable)
		d.ReseauxPing = append(d.ReseauxPing, choixIpam{Valeur: p, Nom: q.T("plus vu"), Coche: true})
	}
	for _, r := range d.ReseauxPing {
		if r.Coche {
			d.ReseauxPingCoches++
		}
	}
	c.rendre(q, "ipam-reglages", "IPAM", "reglages", d)
}

func (c *Console) postIpamReglages(q *req) {
	ctx := q.r.Context()
	f := champs{q}
	avant, err := ipam.Lire(ctx, c.db) // avant la transaction (une seule connexion)
	if err != nil && f.texte("action") != "defaut" {
		c.retour(q, "/settings/ipam", errReglage(err), "")
		return
	}
	r := ipam.Defaut()
	if f.texte("action") != "defaut" {
		var errs []error
		// Part des réglages en place : un champ absent du formulaire garde
		// sa valeur.
		r = avant
		// Actif : gardé tel quel, il se règle dans Réglages › Fonctions.
		r.Agents, r.UniFi = f.coche("agents"), f.coche("unifi")
		r.LibreJours, r.PleinPct, r.HistoriqueJours = f.entier("libre_jours", &errs), f.entier("plein_pct", &errs), f.entier("historique_jours", &errs)
		// Étape 2 (SPEC § 163). Champs présents seulement dans le formulaire
		// complet (« etape2 ») : un ancien formulaire ne les efface pas.
		if f.texte("etape2") == "1" {
			r.Voisins, r.Leazone, r.Ping, r.AlerteInconnu = f.coche("voisins"), f.coche("leazone"), f.coche("ping"), f.coche("alerte_inconnu")
			r.PingHeures = f.entier("ping_heures", &errs)
			r.Decouverte = f.coche("decouverte")
			// Machines : celles listées et décochées sont exclues ; une
			// machine ajoutée plus tard lit ses voisins (défaut).
			machines, err := machinesAvecAgent(ctx, c.db)
			if err != nil {
				c.retour(q, "/settings/ipam", err, "")
				return
			}
			cochees := map[string]bool{}
			for _, m := range q.r.PostForm["voisins_machine"] {
				cochees[m] = true
			}
			r.VoisinsExclus = nil
			for _, m := range machines {
				if !cochees[m] {
					r.VoisinsExclus = append(r.VoisinsExclus, m)
				}
			}
			r.PingReseaux = nil
			for _, p := range q.r.PostForm["ping_reseau"] {
				r.PingReseaux = append(r.PingReseaux, strings.TrimSpace(p))
			}
		}
		// Priorité des noms (SPEC § 164) : champ du formulaire récent
		// seulement (absent : valeur gardée).
		if f.present("noms_priorite") {
			r.NomsPriorite = f.texte("noms_priorite")
		}
		if len(errs) > 0 {
			c.retour(q, "/settings/ipam", errors.Join(errs...), "")
			return
		}
	} else {
		r.Actif = avant.Actif // « Valeurs par défaut » n'active ni ne coupe
	}
	if err := r.Valider(); err != nil {
		c.retour(q, "/settings/ipam", err, "")
		return
	}
	b, _ := json.Marshal(r)
	a, _ := json.Marshal(avant)
	tx, err := c.db.BeginTx(ctx, nil)
	if err == nil {
		err = errors.Join(ecrireReglage(ctx, tx, ipam.Cle, string(b), q.qui(), q.t),
			Auditer(ctx, tx, q.qui(), "reglages_ipam", ipam.Cle, string(a), string(b), q.ip.String(), q.t))
		// Alerte « appareil inconnu » activée : les inconnus déjà là ne sont
		// pas signalés (pas de rafale), seuls les nouveaux le seront.
		if err == nil && r.AlerteInconnu && !avant.AlerteInconnu {
			err = ipam.MarquerInconnusSignales(ctx, tx, q.t)
		}
		if err == nil {
			err = tx.Commit()
		} else {
			_ = tx.Rollback()
		}
	}
	if err == nil {
		c.retenirIpam(r.Actif)
		// Activé ou coupé : les agents relisent leur configuration tout de
		// suite (préfixe et MAC envoyés ou non).
		if r.Actif != avant.Actif || r.Voisins != avant.Voisins || r.Ping != avant.Ping || r.PingHeures != avant.PingHeures || r.Decouverte != avant.Decouverte ||
			!slices.Equal(r.VoisinsExclus, avant.VoisinsExclus) || !slices.Equal(r.PingReseaux, avant.PingReseaux) {
			flotte.SignalerConfig()
		}
	}
	message := "réglages des adresses IP enregistrés"
	switch {
	case r.Actif && !avant.Actif:
		message = "adresses IP activées : premier relevé dans les 5 minutes"
	case !r.Actif && avant.Actif:
		message = "adresses IP désactivées : les agents n'envoient plus le préfixe ni la MAC"
	}
	c.retour(q, "/settings/ipam", err, message)
}
