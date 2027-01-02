// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/ipam"
)

// Vue physique du schéma réseau (SPEC § 214.6) : qui est branché sur quel
// port de quel switch. Le dessin ne connaît aucune marque : il lit un
// modèle commun (appareils, liens) rempli par des sources, dans l'ordre
// de confiance :
//
//  1. LLDP et CDP relevés en SNMP (mirador_topo_voisin_info) : câbles vus
//     des deux côtés ;
//  2. UniFi (mirador_unifi_lien_info) : port parent des équipements et
//     des clients filaires, borne des clients Wi-Fi ;
//  3. table des MAC des switchs (mirador_topo_mac_info) : appareils sans
//     LLDP, placés sur le port où leur adresse est apprise ; plusieurs
//     appareils physiques derrière un même port = switch non géré déduit.
//
// Un appareil est reconnu par son adresse MAC (agents, IPAM, UniFi,
// LLDP), sinon par son nom (machine du parc), sinon par son adresse IP.

// Limites du dessin.
const (
	maxFeuillesPhys  = 12 // appareils sous un switch (sauf « déplier »)
	maxAppareilsPhys = 400
	largeurInfra     = 220.0
	ecartInfra       = 26.0
)

// Genres d'appareils (icône, rôle dans l'arbre).
const (
	genreRouteur   = "routeur"
	genreSwitch    = "switch"
	genreBorne     = "borne"
	genreNonGere   = "nongere"
	genreServeur   = "serveur"
	genreTelephone = "telephone"
	genrePoste     = "poste"
	genreInconnu   = "inconnu"
)

// infra : le genre forme l'arbre (les autres sont des feuilles).
func infra(g string) bool {
	return g == genreRouteur || g == genreSwitch || g == genreBorne || g == genreNonGere || g == genreHote
}

// appareilPhys : un appareil du dessin.
type appareilPhys struct {
	cle, nom, genre string
	machine         string // machine du parc (vide : appareil vu seulement sur le réseau)
	ip, mac         string
	gere            bool   // relevé (SNMP ou UniFi) : ses ports sont connus
	source          string // d'où il est connu (snmp, unifi, lldp, mac…)
	nomUniFi        string // nom dans le contrôleur UniFi (compteurs des ports)
	// Adresse MAC officielle par source, et équipement réseau UniFi : deux
	// appareils de même nom restent deux (schema_identite.go).
	officielles map[string]string
	equipement  bool
	wifi        []string
	// Arbre (après orientation).
	parent  *appareilPhys
	lien    *lienPhys
	enfants []*appareilPhys
}

// boite : dessiné en boîte (équipement d'infrastructure, ou appareil qui en
// porte d'autres : téléphone IP avec un poste derrière) ; sinon une puce.
func (a *appareilPhys) boite() bool {
	return infra(a.genre) || len(a.enfants) > 0
}

// lienPhys : un câble (ou un lien Wi-Fi d'un équipement).
type lienPhys struct {
	a, b         *appareilPhys
	portA, portB string  // noms des ports de chaque côté (vides : inconnus)
	vitesse      float64 // Mbit/s (0 : inconnue)
	source       string  // lldp, cdp, unifi, mac
	deduit       bool    // table des MAC ou switch non géré deviné
	wifi         bool
	lent         bool // alerte « lien plus lent que prévu » active
	// VLAN du câble (SPEC § 254.7) : celui du port d'accès (0 : inconnu),
	// ou trunk (plusieurs VLAN tagués).
	vlan  int
	trunk bool
	// Compteurs d'octets de chaque côté (onglet Débits, SPEC § 214.7) :
	// « s:instance\x00ifIndex » (SNMP), « u:nom\x00port » (UniFi), ou
	// « ?:clé\x00port » (UniFi, nom porté par deux équipements : le port est
	// connu, pas ses mesures).
	cptA, cptB string
	// Débits (bit/s) vers l'enfant (bas) et vers le parent (haut), lus
	// seulement pour l'onglet Débits ; occ : occupation (0 à 1, -1 :
	// vitesse du lien inconnue).
	bas, haut float64
	aDebit    bool
	occ       float64
	// cleDebit : compteurs lus (clé de cpt, ou « a:machine » : carte de la
	// machine) ; inverse : débit « bas » = entrée du port (compteurs du
	// côté de l'enfant, ou carte de la machine).
	cleDebit string
	inverse  bool
	// lagPorts : ports d'un LAG UniFi (débits additionnés), nil sinon.
	lagPorts []string
}

// noterCompteur : compteurs du port du côté de x (le premier gardé).
func (l *lienPhys) noterCompteur(x *appareilPhys, cle string) {
	if l == nil {
		return
	}
	if l.a == x && l.cptA == "" {
		l.cptA = cle
	} else if l.b == x && l.cptB == "" {
		l.cptB = cle
	}
}

// noterLAG : ports du LAG de ce lien (nil : pas de lien, un appareil n'est
// pas relié à lui-même).
func (l *lienPhys) noterLAG(ports []string) {
	if l != nil {
		l.lagPorts = ports
	}
}

// portDe : port du lien du côté de x (et de l'autre côté).
func (l *lienPhys) portDe(x *appareilPhys) (moi, autre string) {
	if l.a == x {
		return l.portA, l.portB
	}
	return l.portB, l.portA
}

// physique : modèle de la vue.
type physique struct {
	appareils []*appareilPhys
	parCle    map[string]*appareilPhys
	parMac    map[string]*appareilPhys
	liens     []*lienPhys
	racines   []*appareilPhys
	sansLien  []flotte.InfoMachine // machines du parc sans branchement connu
	directes  []flotte.InfoMachine // sans branchement, accès Internet direct (VPS)
	// Débit de la carte des machines en accès direct (onglet Débits).
	liensDirects map[string]*lienPhys
	// Index pour reconnaître un appareil.
	machines map[string]flotte.InfoMachine // nom → machine
	parNom   nomsMachines                  // nom → machine
	macParc  map[string]string             // MAC → machine
	ipParc   map[string]string             // IP → machine
	ipam     map[string]ipam.Adresse       // MAC → adresse IPAM
	// Ports relevés : instance → ifIndex → port.
	ports map[string]map[string]*portReleve
	lag   lagUniFi // ports agrégés UniFi
	// homonymes : noms portés par plusieurs équipements UniFi. Les mesures de
	// leurs ports (vitesse, octets, LAG, table des MAC) ne disent que le nom :
	// on ne sait pas duquel elles viennent, elles ne sont pas montrées.
	homonymes map[string]bool
	// Chiffres.
	geresSNMP, geresUniFi, nonGeres, lents int
}

// portReleve : un port d'un équipement relevé en SNMP.
type portReleve struct {
	nom     string
	vitesse float64
	macs    int
	voisin  bool // LLDP ou CDP y voit un équipement
	// VLAN du port (Q-BRIDGE, SPEC § 254.7) : non tagué (0 : inconnu) et
	// nombre de VLAN tagués (plus de 0 : trunk).
	vlan, tagues int
	genre        string // ifType (6 : Ethernet…), pour la façade
}

// macNorm : adresse MAC comparable (minuscules, « : »), ou "".
func macNorm(s string) string {
	s = strings.ToLower(strings.TrimSpace(strings.ReplaceAll(s, "-", ":")))
	if len(s) != 17 || strings.Count(s, ":") != 5 || s == "00:00:00:00:00:00" {
		return ""
	}
	return s
}

// macVirtuelle : adresse d'une machine virtuelle ou d'un conteneur
// (constructeurs d'hyperviseurs, ou adresse administrée localement :
// Docker, VM, adresse aléatoire). Ne compte pas pour deviner un switch non
// géré.
func macVirtuelle(m string) bool {
	if len(m) < 8 {
		return false
	}
	for _, p := range []string{"bc:24:11", "52:54:00", "00:15:5d", "00:50:56", "00:0c:29", "00:05:69", "08:00:27", "00:16:3e", "00:1c:42"} {
		if strings.HasPrefix(m, p) {
			return true
		}
	}
	b, err := strconv.ParseUint(m[:2], 16, 8)
	return err == nil && b&0x02 != 0
}

func (p *physique) ajouter(cle, nom, genre string) *appareilPhys {
	if a := p.parCle[cle]; a != nil {
		return a
	}
	a := &appareilPhys{cle: cle, nom: nom, genre: genre}
	p.parCle[cle] = a
	p.appareils = append(p.appareils, a)
	return a
}

func (p *physique) noterMac(a *appareilPhys, mac string) {
	if m := macNorm(mac); m != "" {
		if _, deja := p.parMac[m]; !deja {
			p.parMac[m] = a
		}
		if a.mac == "" {
			a.mac = m
		}
	}
}

// appareilMachine : l'appareil d'une machine du parc (créé au besoin).
func (p *physique) appareilMachine(nom string) *appareilPhys {
	a := p.ajouter("m:"+nom, nom, genreServeur)
	a.machine = nom
	if m, ok := p.machines[nom]; ok && a.ip == "" {
		a.ip = m.DerniereIP
	}
	return a
}

// parAdresse : appareil connu par sa MAC ; nil sinon.
func (p *physique) parAdresse(mac string) *appareilPhys {
	m := macNorm(mac)
	if m == "" {
		return nil
	}
	if a := p.parMac[m]; a != nil {
		return a
	}
	if machine, ok := p.macParc[m]; ok {
		a := p.appareilMachine(machine)
		p.noterMac(a, m)
		return a
	}
	return nil
}

// trouver : appareil connu par MAC, nom ou IP ; nil sinon. Le nom et l'IP ne
// comptent pas quand la source a déjà donné une autre adresse officielle à
// l'appareil : c'est un autre appareil.
func (p *physique) trouver(id identite) *appareilPhys {
	a := p.parAdresse(id.mac)
	if a == nil {
		a = p.parNomOuIP(id)
	}
	if a != nil {
		a.noterIdentite(id)
	}
	return a
}

func (p *physique) parNomOuIP(id identite) *appareilPhys {
	machine := func(nom string) *appareilPhys {
		if a := p.parCle["m:"+nom]; a != nil && a.autreQue(id) {
			return nil
		}
		a := p.appareilMachine(nom)
		p.noterMac(a, id.mac)
		return a
	}
	if k := cleNom(id.nom); k != "" {
		if m := p.parNom.trouver(id.nom); m != "" {
			if a := machine(m); a != nil {
				return a
			}
		}
		for _, a := range p.appareils {
			if a.machine == "" && cleNom(a.nom) == k && memeNom(a.nom, id.nom) && !a.autreQue(id) {
				return a
			}
		}
	}
	if id.ip != "" {
		if m, ok := p.ipParc[id.ip]; ok {
			return machine(m)
		}
	}
	return nil
}

// obtenir : appareil connu, sinon nouveau (nommé par l'IPAM si possible).
// repli : identifiant de l'appareil quand il n'a ni adresse MAC ni nom
// (châssis LLDP qui n'est pas une MAC).
func (p *physique) obtenir(id identite, repli, genre, source string) *appareilPhys {
	if a := p.trouver(id); a != nil {
		return a
	}
	m, nom, ip := macNorm(id.mac), id.nom, id.ip
	if nom == "" {
		if ad, ok := p.ipam[m]; ok {
			nom = ad.Nom
			if ip == "" && ad.IP.IsValid() {
				ip = ad.IP.String()
			}
		}
	}
	cle := "x:" + m
	if nom == "" {
		nom = premierNonVide(m, premierNonVide(repli, ip))
	}
	if m == "" {
		cle = "n:" + nom
	}
	a := p.ajouter(cle, nom, genre)
	a.ip, a.source = ip, source
	p.noterMac(a, m)
	a.noterIdentite(id)
	return a
}

// relier : ajoute un lien (un seul par paire d'appareils : le premier,
// de la source la plus sûre, est gardé ; les ports manquants sont
// complétés par les suivants).
func (p *physique) relier(a *appareilPhys, portA string, b *appareilPhys, portB string, vitesse float64, source string, deduit, wifi bool) *lienPhys {
	if a == nil || b == nil || a == b {
		return nil
	}
	for _, l := range p.liens {
		if (l.a == a && l.b == b) || (l.a == b && l.b == a) {
			if l.a == a {
				l.portA, l.portB = premierNonVide(l.portA, portA), premierNonVide(l.portB, portB)
			} else {
				l.portA, l.portB = premierNonVide(l.portA, portB), premierNonVide(l.portB, portA)
			}
			if l.vitesse == 0 {
				l.vitesse = vitesse
			}
			return l
		}
	}
	l := &lienPhys{a: a, b: b, portA: portA, portB: portB, vitesse: vitesse, source: source, deduit: deduit, wifi: wifi}
	p.liens = append(p.liens, l)
	return l
}

// premierNonVide : première valeur non vide.
func premierNonVide(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// genreCaps : genre d'un voisin LLDP/CDP selon ses capacités. Un téléphone
// IP a un petit switch dedans (prise pour le poste) : il annonce les deux et
// reste un téléphone.
func genreCaps(caps int) string {
	switch {
	case caps&2 != 0:
		return genreRouteur
	case caps&4 != 0:
		return genreBorne
	case caps&8 != 0:
		return genreTelephone
	case caps&1 != 0:
		return genreSwitch
	}
	return genreInconnu
}

// genreUniFi : genre d'un appareil UniFi selon son type.
func genreUniFi(t string) string {
	switch t {
	case "uap":
		return genreBorne
	case "usw":
		return genreSwitch
	case "ugw", "udm", "uxg", "udr":
		return genreRouteur
	}
	return genreSwitch
}

// construirePhysique : toutes les sources, puis l'arbre.
func (c *Console) construirePhysique(ctx context.Context, q *req, site string, ms []flotte.InfoMachine, donnees *ipam.Donnees, etats etatsAlertes) *physique {
	p := &physique{parCle: map[string]*appareilPhys{}, parMac: map[string]*appareilPhys{}, machines: map[string]flotte.InfoMachine{},
		parNom: nomsMachines{}, macParc: map[string]string{}, ipParc: map[string]string{}, ipam: map[string]ipam.Adresse{},
		ports: map[string]map[string]*portReleve{}}
	for _, m := range ms {
		if m.Statut != "approuvee" {
			continue
		}
		p.machines[m.Nom] = m
		p.parNom.ajouter(m.Nom)
		p.noterDerniereIP(m)
	}
	p.noterIPAM(donnees)
	lire := func(expr string, f func(e map[string]string, v float64)) { c.lireEchantillons(ctx, q.t, expr, f) }
	// Adresses MAC des machines du parc (agents).
	lire(`max by (instance, mac) (mirador_adresse_info{mac!=""})`, func(e map[string]string, _ float64) {
		if _, ok := p.machines[e["instance"]]; ok {
			if m := macNorm(e["mac"]); m != "" {
				p.macParc[m] = e["instance"]
			}
		}
	})

	// 1. Équipements relevés en SNMP : ports, MAC, nom.
	port := func(inst, idx string) *portReleve {
		if p.ports[inst] == nil {
			p.ports[inst] = map[string]*portReleve{}
		}
		if p.ports[inst][idx] == nil {
			p.ports[inst][idx] = &portReleve{}
		}
		return p.ports[inst][idx]
	}
	geres := map[string]*appareilPhys{} // instance → appareil
	gere := func(inst string) *appareilPhys {
		if a := geres[inst]; a != nil {
			return a
		}
		if _, ok := p.machines[inst]; !ok {
			return nil // équipement inconnu ou retiré
		}
		a := p.appareilMachine(inst)
		a.genre, a.gere, a.source = genreSwitch, true, "snmp"
		geres[inst] = a
		p.geresSNMP++
		return a
	}
	lire(`last_over_time(mirador_topo_equipement_info[15m])`, func(e map[string]string, _ float64) {
		if a := gere(e["instance"]); a != nil {
			p.noterMac(a, e["chassis"])
			a.noterIdentite(identite{mac: e["chassis"], officiel: officielLLDP})
		}
	})
	lire(`last_over_time(mirador_topo_port_info[15m])`, func(e map[string]string, _ float64) {
		if a := gere(e["instance"]); a != nil {
			pr := port(e["instance"], e["ifIndex"])
			pr.nom, pr.genre = e["ifName"], e["type"]
			p.noterMac(a, e["mac"])
		}
	})
	lire(`max by (instance, ifIndex) (ifHighSpeed)`, func(e map[string]string, v float64) {
		if pr := p.ports[e["instance"]]; pr != nil && pr[e["ifIndex"]] != nil {
			pr[e["ifIndex"]].vitesse = v
		}
	})
	lire(`last_over_time(mirador_topo_port_vlan[15m])`, func(e map[string]string, _ float64) {
		if pr := p.ports[e["instance"]]; pr != nil && pr[e["ifIndex"]] != nil {
			pr[e["ifIndex"]].vlan, _ = strconv.Atoi(e["vlan"])
		}
	})
	lire(`last_over_time(mirador_topo_port_tagues[15m])`, func(e map[string]string, v float64) {
		if pr := p.ports[e["instance"]]; pr != nil && pr[e["ifIndex"]] != nil {
			pr[e["ifIndex"]].tagues = int(v)
		}
	})
	lire(`last_over_time(mirador_topo_port_macs[15m])`, func(e map[string]string, v float64) {
		if geres[e["instance"]] != nil {
			port(e["instance"], e["ifIndex"]).macs = int(v)
		}
	})
	nomPort := func(inst, idx string) string {
		if pr := p.ports[inst][idx]; pr != nil && pr.nom != "" {
			return pr.nom
		}
		return idx
	}
	vitessePort := func(inst, idx string) float64 {
		if pr := p.ports[inst][idx]; pr != nil {
			return pr.vitesse
		}
		return 0
	}

	// 2. UniFi : équipements, puis branchements.
	unifiParMac := map[string]*appareilPhys{}
	nomsUniFi := map[string]string{} // nom → MAC de l'équipement
	p.homonymes = map[string]bool{}
	connus := func(cle string) func(e map[string]string) bool {
		return func(e map[string]string) bool {
			m := macNorm(e[cle])
			return m != "" && (p.parMac[m] != nil || p.macParc[m] != "")
		}
	}
	c.lireConnusDAbord(ctx, q.t, `last_over_time(unpoller_device_info[15m])`, connus("mac"), func(e map[string]string, _ float64) {
		mac := macNorm(e["mac"])
		id := identite{mac: mac, nom: e["name"], ip: e["ip"], officiel: officielUniFi, equipement: true}
		a := p.trouver(id)
		if a == nil {
			a = p.ajouter("u:"+premierNonVide(mac, e["name"]), premierNonVide(e["name"], mac), genreUniFi(e["type"]))
			a.ip = e["ip"]
			p.noterMac(a, mac)
			a.noterIdentite(id)
		}
		if !a.gere {
			p.geresUniFi++
		}
		a.genre, a.gere, a.source = genreUniFi(e["type"]), true, premierNonVide(a.source, "unifi")
		a.nomUniFi = premierNonVide(a.nomUniFi, e["name"])
		if mac != "" {
			if n, deja := nomsUniFi[e["name"]]; deja && n != mac {
				p.homonymes[e["name"]] = true
			}
			nomsUniFi[e["name"]] = mac
			unifiParMac[mac] = a
		}
	})
	// LAG : un seul lien par agrégat, vitesse et débits additionnés.
	p.lag = c.lireLAG(ctx, q)
	vitesseUniFi := map[string]float64{} // nom équipement \x00 numéro de port → Mbit/s
	lire(`max by (name, port_num) (unpoller_device_port_port_speed_bps)`, func(e map[string]string, v float64) {
		num, _ := p.lag.port(e["name"], e["port_num"])
		vitesseUniFi[e["name"]+"\x00"+num] += v / 1e6
	})

	// 3. LLDP et CDP.
	c.lireConnusDAbord(ctx, q.t, `last_over_time(mirador_topo_voisin_info[15m])`, connus("chassis"), func(e map[string]string, caps float64) {
		a := geres[e["instance"]]
		if a == nil {
			return
		}
		g := genreCaps(int(caps))
		id := identite{mac: e["chassis"], nom: e["nom"], ip: e["adresse"]}
		if infra(g) { // un serveur peut donner une adresse par carte réseau
			id.officiel = officielLLDP
		}
		v := p.obtenir(id, e["chassis"], g, e["source"])
		if infra(g) && (v.genre == genreServeur || v.genre == genreInconnu) || g == genreTelephone && v.genre == genreInconnu {
			v.genre = g
		}
		idx := e["ifIndex"]
		port(e["instance"], idx).voisin = infra(v.genre) || v.gere
		portV := premierNonVide(e["port_desc"], e["port"])
		l := p.relier(a, nomPort(e["instance"], idx), v, portV, vitessePort(e["instance"], idx), e["source"], false, false)
		l.noterCompteur(a, "s:"+e["instance"]+"\x00"+idx)
	})

	// 4. UniFi : branchements (équipements, clients filaires, Wi-Fi).
	c.lireConnusDAbord(ctx, q.t, `last_over_time(mirador_unifi_lien_info[15m])`, connus("mac"), func(e map[string]string, v float64) {
		parent := unifiParMac[macNorm(e["parent_mac"])]
		if parent == nil {
			parent = p.parMac[macNorm(e["parent_mac"])]
		}
		if parent == nil {
			return
		}
		if e["type"] == "wifi" && e["genre"] == "client" {
			if len(parent.wifi) < 500 {
				parent.wifi = append(parent.wifi, premierNonVide(e["name"], e["mac"]))
			}
			return
		}
		genre := genreInconnu
		if e["genre"] == "equipement" {
			genre = genreSwitch
		}
		enfant := p.obtenir(identite{mac: e["mac"], nom: e["name"], officiel: officielUniFi, equipement: e["genre"] == "equipement"}, "", genre, "unifi")
		nomP := premierNonVide(parent.nomUniFi, parent.nom)
		lag, vitesses, compteur := p.lag, vitesseUniFi, "u:"+nomP
		if p.homonymes[nomP] {
			lag, vitesses, compteur = lagUniFi{}, nil, "?:"+parent.cle
		}
		num, portP := lag.port(nomP, e["parent_port"])
		if num != "" && (v == 0 || lag.ports(nomP, num) != nil) {
			v = vitesses[nomP+"\x00"+num]
		}
		l := p.relier(parent, portP, enfant, "", v, "unifi", false, e["type"] == "wifi")
		if num != "" {
			l.noterCompteur(parent, compteur+"\x00"+num)
			l.noterLAG(lag.ports(nomP, num))
		}
	})
	// 4 bis. Table des MAC des ports UniFi : machines du parc que le
	// contrôleur ne liste pas comme clientes (passerelle OPNsense…).
	c.placerMacsUniFi(ctx, q, p, p.lag, vitesseUniFi)

	// Invités connus (vue Hébergement) : ils suivent leur hôte.
	iv := c.lireInvitesPhys(ctx, q, p)

	// 5. Table des MAC : appareils sur les ports qui n'ont pas de voisin
	// LLDP/CDP. Une adresse vue sur plusieurs ports va à celui qui en a
	// le moins (le plus près de l'appareil).
	type place struct {
		inst, idx string
		macs      int
	}
	meilleur := map[string]place{}
	lire(`last_over_time(mirador_topo_mac_info[15m])`, func(e map[string]string, _ float64) {
		inst, idx, mac := e["instance"], e["ifIndex"], macNorm(e["mac"])
		pr := p.ports[inst][idx]
		if geres[inst] == nil || mac == "" || pr == nil || pr.voisin {
			return
		}
		if a := p.parMac[mac]; a != nil && a == geres[inst] {
			return // le switch lui-même
		}
		if b, ok := meilleur[mac]; !ok || pr.macs < b.macs || (pr.macs == b.macs && inst+idx < b.inst+b.idx) {
			meilleur[mac] = place{inst, idx, pr.macs}
		}
	})
	parPort := map[place][]string{}
	for mac, pl := range meilleur {
		pl.macs = 0
		parPort[pl] = append(parPort[pl], mac)
	}
	places := make([]place, 0, len(parPort))
	for pl := range parPort {
		places = append(places, pl)
	}
	sort.Slice(places, func(i, j int) bool { return places[i].inst+"\x00"+places[i].idx < places[j].inst+"\x00"+places[j].idx })
	deja := func(a *appareilPhys) bool {
		for _, l := range p.liens {
			if l.a == a || l.b == a {
				return true
			}
		}
		return false
	}
	for _, pl := range places {
		macs := parPort[pl]
		sort.Strings(macs)
		// Appareils physiques distincts sur ce port (les adresses
		// virtuelles suivent leur hôte : elles ne comptent pas).
		var physiques, virtuels []*appareilPhys
		vus := map[*appareilPhys]bool{}
		for _, mac := range macs {
			a := p.obtenir(identite{mac: mac}, "", genreInconnu, "mac")
			if vus[a] || (deja(a) && a.source != "mac") {
				continue // déjà placé par LLDP ou UniFi
			}
			vus[a] = true
			if (macVirtuelle(mac) && a.machine == "") || iv.hote(a) != "" {
				virtuels = append(virtuels, a)
				continue
			}
			physiques = append(physiques, a)
		}
		sw := geres[pl.inst]
		nom, vitesse := nomPort(pl.inst, pl.idx), vitessePort(pl.inst, pl.idx)
		cle := "s:" + pl.inst + "\x00" + pl.idx
		switch {
		case len(physiques) >= 2:
			// Plusieurs appareils derrière un port sans LLDP : un switch
			// non géré entre les deux (déduit, en pointillés).
			ng := p.ajouter("ng:"+pl.inst+"/"+pl.idx, q.T("Switch non géré"), genreNonGere)
			ng.source = "mac"
			p.nonGeres++
			p.relier(sw, nom, ng, "", vitesse, "mac", true, false).noterCompteur(sw, cle)
			for _, a := range physiques {
				p.relier(ng, "", a, "", 0, "mac", true, false)
			}
		case len(physiques) == 1:
			p.relier(sw, nom, physiques[0], "", vitesse, "mac", false, false).noterCompteur(sw, cle)
			// Une machine du parc et des adresses de VM : un hôte, ses VM
			// dessous (déduites ; les invités connus sont rangés ensuite).
			if h := physiques[0]; h.machine != "" && len(virtuels) > 0 {
				devenirHote(h)
				for _, v := range virtuels {
					p.relier(h, "", v, "", 0, "mac", iv.hote(v) == "", false)
				}
			}
		case len(virtuels) > 0:
			// Seulement des adresses virtuelles : la première représente
			// l'hôte (VM ou conteneur sans agent).
			p.relier(sw, nom, virtuels[0], "", vitesse, "mac", true, false).noterCompteur(sw, cle)
		}
	}

	// Invités sous leur hôte, puis ports qui portent plusieurs appareils
	// (le débit d'un port n'est donné qu'une fois, retour du 13/12).
	p.rangerInvites(iv)
	// Pare-feu sans agent (OPNsense, pfSense par Telegraf) : la passerelle.
	// Avant le partage des ports : un routeur garde son port (pas de
	// switch non géré inventé devant lui).
	c.marquerPareFeux(ctx, q, p, iv)
	p.partagerPorts(q)

	// Liens lents (alerte active, SPEC § 214.6).
	for _, l := range p.liens {
		for _, cote := range []struct {
			a    *appareilPhys
			port string
		}{{l.a, l.portA}, {l.b, l.portB}} {
			if cote.a.machine != "" && cote.port != "" && etats.liensLents[cote.a.machine+"\x00"+cote.port] {
				l.lent = true
			}
		}
		if l.lent {
			p.lents++
		}
	}
	p.noterVLANs()
	p.orienter()
	p.filtrerSite(site)
	// Machines du parc sans branchement connu (du site).
	for _, m := range ms {
		if m.Statut != "approuvee" || (site != "" && m.Site != site) {
			continue
		}
		if a := p.parCle["m:"+m.Nom]; a == nil || (a.parent == nil && len(a.enfants) == 0 && !slices.Contains(p.racines, a)) {
			p.sansLien = append(p.sansLien, m)
		}
	}
	// Celles dont la route par défaut sort sur une adresse publique : accès
	// Internet direct (VPS), pas un branchement inconnu.
	p.sansLien, p.directes = c.directes(ctx, q, p.sansLien)
	return p
}

// noterVLANs : VLAN de chaque câble, lu sur le port d'un switch relevé en
// SNMP (Q-BRIDGE, SPEC § 254.7) : trunk si un des deux ports porte des
// VLAN tagués, sinon le VLAN non tagué du port. Un réseau d'un seul VLAN
// (tous les ports dans le même, aucun trunk) n'est pas coloré : la couleur
// n'apprendrait rien.
func (p *physique) noterVLANs() {
	parNom := map[string]map[string]*portReleve{} // instance → nom du port
	for inst, ports := range p.ports {
		for idx, pr := range ports {
			if parNom[inst] == nil {
				parNom[inst] = map[string]*portReleve{}
			}
			parNom[inst][premierNonVide(pr.nom, idx)] = pr
		}
	}
	vus := map[int]bool{}
	trunks := false
	for _, l := range p.liens {
		for _, cote := range []struct {
			a    *appareilPhys
			port string
		}{{l.a, l.portA}, {l.b, l.portB}} {
			pr := parNom[cote.a.machine][cote.port]
			if cote.a.machine == "" || pr == nil {
				continue
			}
			if pr.tagues > 0 {
				l.trunk, l.vlan = true, 0
			} else if pr.vlan > 0 && !l.trunk && l.vlan == 0 {
				l.vlan = pr.vlan
			}
		}
		if l.trunk {
			trunks = true
		} else if l.vlan > 0 {
			vus[l.vlan] = true
		}
	}
	if len(vus) < 2 && !trunks {
		for _, l := range p.liens {
			l.vlan = 0
		}
	}
}

// vlansCables : VLAN des câbles d'accès, et s'il y a des trunks.
func (p *physique) vlansCables() (vlans []int, trunk bool) {
	vus := map[int]bool{}
	for _, l := range p.liens {
		if l.trunk {
			trunk = true
		} else if l.vlan > 0 && !vus[l.vlan] {
			vus[l.vlan] = true
			vlans = append(vlans, l.vlan)
		}
	}
	slices.Sort(vlans)
	return vlans, trunk
}

// lireEchantillons : valeurs d'une requête instantanée, étiquettes en
// table ; rien si les métriques ne sont pas lisibles (NaN ignorés).
func (c *Console) lireEchantillons(ctx context.Context, t time.Time, expr string, f func(e map[string]string, v float64)) {
	if c.lecteur == nil {
		return
	}
	ech, err := c.instantParc(ctx, expr, t)
	if err != nil {
		return
	}
	for _, x := range ech {
		if math.IsNaN(x.Valeur) || math.IsInf(x.Valeur, 0) {
			continue
		}
		e := map[string]string{}
		x.Etiquettes.Range(func(l labelsLabel) { e[l.Name] = l.Value })
		f(e, x.Valeur)
	}
}

// lireConnusDAbord : comme lireEchantillons, les lignes d'un appareil déjà
// connu (sa MAC est celle d'une machine du parc) en premier. Sans cela, une
// ligne sans adresse connue pourrait prendre la place de la machine qui a le
// même nom, selon l'ordre des séries.
func (c *Console) lireConnusDAbord(ctx context.Context, t time.Time, expr string, connu func(e map[string]string) bool, f func(e map[string]string, v float64)) {
	type ligne struct {
		e map[string]string
		v float64
	}
	var connues, autres []ligne
	c.lireEchantillons(ctx, t, expr, func(e map[string]string, v float64) {
		if connu(e) {
			connues = append(connues, ligne{e, v})
		} else {
			autres = append(autres, ligne{e, v})
		}
	})
	for _, l := range append(connues, autres...) {
		f(l.e, l.v)
	}
}

// orienter : arbre à partir des racines (routeurs d'abord, puis les
// équipements gérés les plus reliés), en largeur.
func (p *physique) orienter() {
	degre := map[*appareilPhys]int{}
	voisins := map[*appareilPhys][]*lienPhys{}
	for _, l := range p.liens {
		degre[l.a]++
		degre[l.b]++
		voisins[l.a] = append(voisins[l.a], l)
		voisins[l.b] = append(voisins[l.b], l)
	}
	candidats := make([]*appareilPhys, 0, len(p.appareils))
	for _, a := range p.appareils {
		if degre[a] > 0 || a.gere || a.genre == genreRouteur {
			candidats = append(candidats, a)
		}
	}
	rang := func(a *appareilPhys) int {
		switch {
		case a.genre == genreRouteur:
			return 0
		case a.gere && a.genre == genreSwitch:
			return 1
		case infra(a.genre):
			return 2
		}
		return 3
	}
	sort.SliceStable(candidats, func(i, j int) bool {
		a, b := candidats[i], candidats[j]
		if rang(a) != rang(b) {
			return rang(a) < rang(b)
		}
		if degre[a] != degre[b] {
			return degre[a] > degre[b]
		}
		return a.nom < b.nom
	})
	vu := map[*appareilPhys]bool{}
	for _, r := range candidats {
		if vu[r] {
			continue
		}
		vu[r] = true
		p.racines = append(p.racines, r)
		file := []*appareilPhys{r}
		for len(file) > 0 {
			x := file[0]
			file = file[1:]
			for _, l := range voisins[x] {
				y := l.b
				if y == x {
					y = l.a
				}
				if vu[y] {
					continue
				}
				vu[y] = true
				y.parent, y.lien = x, l
				x.enfants = append(x.enfants, y)
				file = append(file, y)
			}
		}
	}
	for _, a := range p.appareils {
		sort.SliceStable(a.enfants, func(i, j int) bool {
			x, y := a.enfants[i], a.enfants[j]
			if x.boite() != y.boite() {
				return x.boite()
			}
			px, _ := x.lien.portDe(a)
			py, _ := y.lien.portDe(a)
			if nx, ny := numeroPort(px), numeroPort(py); nx != ny {
				return nx < ny
			}
			return x.nom < y.nom
		})
	}
}

// numeroPort : numéro dans un nom de port (« Port 12 », « ge-0/0/12 »,
// « Gi1/0/12 » → 12), pour trier ; grand si aucun.
func numeroPort(s string) int {
	fin := len(s)
	for fin > 0 && (s[fin-1] < '0' || s[fin-1] > '9') {
		fin--
	}
	debut := fin
	for debut > 0 && s[debut-1] >= '0' && s[debut-1] <= '9' {
		debut--
	}
	if n, err := strconv.Atoi(s[debut:fin]); err == nil {
		return n
	}
	return 1 << 30
}

// filtrerSite : seulement les arbres qui contiennent une machine du site.
func (p *physique) filtrerSite(site string) {
	if site == "" {
		return
	}
	var garde []*appareilPhys
	for _, r := range p.racines {
		if p.contientSite(r, site) {
			garde = append(garde, r)
		}
	}
	p.racines = garde
	// Chiffres et listes du site seulement : appareils de ses arbres.
	var dedans []*appareilPhys
	var marquer func(a *appareilPhys)
	marquer = func(a *appareilPhys) {
		dedans = append(dedans, a)
		for _, e := range a.enfants {
			marquer(e)
		}
	}
	for _, r := range garde {
		marquer(r)
	}
	p.appareils = dedans
	// Câbles aussi : la légende des VLAN vient d'eux.
	p.liens = slices.DeleteFunc(p.liens, func(l *lienPhys) bool { return !slices.Contains(dedans, l.a) || !slices.Contains(dedans, l.b) })
	p.geresSNMP, p.geresUniFi, p.nonGeres, p.lents = 0, 0, 0, 0
	for _, a := range dedans {
		switch {
		case a.gere && a.source == "snmp":
			p.geresSNMP++
		case a.gere:
			p.geresUniFi++
		case a.genre == genreNonGere:
			p.nonGeres++
		}
		if a.lien != nil && a.lien.lent {
			p.lents++
		}
	}
}

func (p *physique) contientSite(a *appareilPhys, site string) bool {
	if m, ok := p.machines[a.machine]; ok && m.Site == site {
		return true
	}
	for _, e := range a.enfants {
		if p.contientSite(e, site) {
			return true
		}
	}
	return false
}

// --- Page ----------------------------------------------------------------------

func (c *Console) vuePhysique(q *req, e etatSchema, d *donneesSchema, ms []flotte.InfoMachine, donnees *ipam.Donnees, etats etatsAlertes) {
	p := c.construirePhysique(q.r.Context(), q, e.site, ms, donnees, etats)
	debits := e.vue == "debits"
	var ws []wanDebits
	if debits {
		ws = c.lireDebits(q.r.Context(), q.t, p)
	}
	places, total := 0, 0
	for _, a := range p.appareils {
		if a.parent != nil {
			total++
			if !infra(a.genre) || a.genre == genreHote {
				places++
			}
		}
	}
	// Chiffres adaptés à ce qui existe (SPEC § 214.8) : seulement les
	// sources présentes, une case vide n'est pas montrée.
	var sources []string
	if p.geresSNMP > 0 {
		sources = append(sources, fmt.Sprintf("SNMP %d", p.geresSNMP))
	}
	if p.geresUniFi > 0 {
		sources = append(sources, fmt.Sprintf("UniFi %d", p.geresUniFi))
	}
	basEq := strings.Join(sources, " · ")
	if n := nbSites(p.sitesVus()); e.site == "" && n > 1 {
		basEq = strings.TrimPrefix(basEq+" · "+q.Tf("sur %d sites", n), " · ")
	}
	d.Chiffres = []chiffreSchema{
		{Titre: q.T("Équipements relevés"), Valeur: strconv.Itoa(p.geresSNMP + p.geresUniFi), Bas: basEq},
		{Titre: q.T("Appareils placés"), Valeur: strconv.Itoa(places), Bas: q.T("sur leur port de switch")},
	}
	if p.nonGeres > 0 {
		d.Chiffres = append(d.Chiffres, chiffreSchema{Titre: q.T("Switchs non gérés"), Valeur: strconv.Itoa(p.nonGeres), Bas: q.T("déduits de la table des MAC")})
	}
	if p.geresSNMP > 0 { // l'alerte LienPlusLent vient du SNMP
		ch := chiffreSchema{Titre: q.T("Liens lents"), Valeur: strconv.Itoa(p.lents), Bas: q.T("plus lents que d'habitude"), Lien: "/alerts"}
		if p.lents > 0 {
			ch.Classe = "attention"
		}
		d.Chiffres = append(d.Chiffres, ch)
	}
	if debits {
		d.Chiffres = c.chiffresDebits(q, p, ws)
	}
	if len(p.racines) == 0 || total == 0 && len(p.racines) < 2 && (len(p.racines) == 0 || len(p.racines[0].enfants) == 0) {
		d.Message = q.T("Aucune donnée de câblage pour l'instant. Il en faut au moins une : relevé SNMP des switchs (LLDP et table des MAC sont lus tout seuls) ou contrôleur UniFi, sur la page du collecteur.")
		if q.admin() {
			d.MessageLien, d.MessageTexteLien = "/machines?type=collecteur", q.T("Voir les collecteurs")
		}
		return
	}
	if e.export == "graphe" { // export complet : tous les appareils
		d.graphe = c.graphePhysique(q, p, ws, etats, e.site, debits)
		return
	}
	d.Dessin = c.dessinPhysique(q, e, p, etats, ws, debits)
	if e.export != "" {
		return
	}
	if debits {
		d.Volet = c.voletDebits(q, e, p, etats)
	} else {
		d.Volet = c.voletPhysique(q, e, p, etats)
	}
}

// iconeGenre : symbole d'un genre d'appareil.
func iconeGenre(g string) string {
	switch g {
	case genreRouteur:
		return "routeur"
	case genreSwitch, genreNonGere:
		return "reseau"
	case genreBorne:
		return "wifi"
	case genreTelephone:
		return "telephone"
	case genreInconnu:
		return "aide"
	}
	return "machines"
}

// vitesseCourte : « 1 G », « 100 M », « 2,5 G ».
func (q *req) vitesseCourte(mbps float64) string {
	switch {
	case mbps <= 0:
		return ""
	case mbps >= 1000:
		return q.V(virgule(strconv.FormatFloat(mbps/1000, 'f', -1, 64))) + " G"
	}
	return strconv.FormatFloat(mbps, 'f', 0, 64) + " M"
}

// portCourt : « Port 12 » → « p12 », « GigabitEthernet1/0/4 » →
// « Gi1/0/4 » (abréviations Cisco, reprises par la plupart des marques) ;
// autres noms gardés (coupés).
func portCourt(s string) string {
	if n, ok := strings.CutPrefix(s, "Port "); ok {
		return "p" + n
	}
	for _, x := range abrevPorts {
		if len(s) > len(x[0]) && strings.EqualFold(s[:len(x[0])], x[0]) {
			return x[1] + strings.TrimSpace(s[len(x[0]):])
		}
	}
	return abreger(s, 12)
}

// abrevPorts : noms longs de ports, du plus long au plus court.
var abrevPorts = [][2]string{
	{"HundredGigabitEthernet", "Hu"}, {"FortyGigabitEthernet", "Fo"}, {"TwentyFiveGigE", "Twe"},
	{"TenGigabitEthernet", "Te"}, {"TwoGigabitEthernet", "Tw"}, {"FiveGigabitEthernet", "Fi"},
	{"GigabitEthernet", "Gi"}, {"FastEthernet", "Fa"}, {"Ethernet", "Eth"}, {"Port-channel", "Po"},
}

// largeurArbre : place prise par un appareil d'infrastructure et ses
// descendants d'infrastructure.
func largeurArbre(a *appareilPhys) float64 {
	l := 0.0
	n := 0
	for _, e := range a.enfants {
		if e.boite() {
			l += largeurArbre(e)
			n++
		}
	}
	if n > 1 {
		l += ecartInfra * float64(n-1)
	}
	return max(largeurInfra, l)
}

func (c *Console) dessinPhysique(q *req, e etatSchema, p *physique, etats etatsAlertes, ws []wanDebits, debits bool) *dessinSchema {
	const marge, pad = 20.0, 12.0
	d := &dessinSchema{Aide: q.T("Schéma physique : switchs, ports et appareils branchés")}
	groupes := p.groupes(e.site)
	cadre := len(groupes) > 1
	larg := 0.0
	for _, g := range groupes {
		larg = max(larg, largeurArbres(g.racines))
	}
	if cadre {
		larg += 2 * pad
	}
	d.L = max(schemaLargeur, larg+2*marge)
	y := 20.0
	for _, g := range groupes {
		x0, l := marge, d.L-2*marge
		iz, y0 := len(d.Zones), y
		if cadre {
			x0, l = marge+pad, l-2*pad
			y += 30
		}
		y = c.arbresPhys(q, e, d, p, g.racines, x0, l, y, etats, ws, debits)
		y = c.zoneSansLien(q, e, d, g.sansLien, x0, l, y+24, etats)
		y = c.zoneDirectes(q, e, d, p, g.directes, x0, l, y+24, etats, debits)
		if cadre {
			titre := q.Tf("SITE %s", strings.ToUpper(g.site))
			if g.site == "" {
				titre = q.T("SANS SITE")
			}
			d.Zones = slices.Insert(d.Zones, iz, zoneDessin{X: marge, Y: y0, L: d.L - 2*marge, H: y - y0 + 10, Titre: titre})
			y += 34
		}
	}
	d.H = y + 10
	// Panneau « Réseaux » : couleurs des VLAN des câbles (SPEC § 254.1) ;
	// pas dans l'onglet Débits (la couleur y dit l'occupation).
	if !debits {
		vlans, trunk := p.vlansCables()
		ajouterPanneau(q, d, etats.palette, vlans, trunk)
	}
	return d
}

// largeurArbres : largeur des arbres posés côte à côte.
func largeurArbres(rs []*appareilPhys) float64 {
	total := 0.0
	for i, r := range rs {
		if i > 0 {
			total += ecartInfra * 2
		}
		total += largeurArbre(r)
	}
	return total
}

// arbresPhys : arbres côte à côte, centrés dans [x0, x0+l], un nuage
// Internet au-dessus de chaque routeur racine ; renvoie le bas.
func (c *Console) arbresPhys(q *req, e etatSchema, d *dessinSchema, p *physique, rs []*appareilPhys, x0, l, y float64, etats etatsAlertes, ws []wanDebits, debits bool) float64 {
	if len(rs) == 0 {
		return y - 24
	}
	total := largeurArbres(rs)
	x := x0
	if l > total {
		x = x0 + (l-total)/2
	}
	haut := y
	for _, r := range rs {
		if r.genre == genreRouteur {
			haut = y + 76
		}
	}
	bas := haut
	for i, r := range rs {
		if i > 0 {
			x += ecartInfra * 2
		}
		lr := largeurArbre(r)
		if r.genre == genreRouteur {
			d.Nuages = append(d.Nuages, nuageDessin{X: x + lr/2, Y: y + 24, Texte: "Internet"})
			ld := lienDessin{D: fmt.Sprintf("M%.1f %.1f V%.1f", x+lr/2, y+38, haut)}
			// Onglet Débits : débit du WAN du routeur, à droite du trait.
			if w := wanDe(ws, r); debits && w != nil && w.ok {
				occ := w.occupation()
				ld.Classe = niveauOcc(occ)
				t := "WAN " + q.fleches(w.bas, w.haut)
				if occ >= 0 {
					t += " · " + pctOcc(occ)
				}
				cl := ""
				if occ >= seuilCharge {
					cl = niveauOcc(occ)
				}
				d.Textes = append(d.Textes, texteDessin{X: x + lr/2 + 8, Y: y + 61, Texte: t, Classe: cl})
			}
			d.Liens = append(d.Liens, ld)
		}
		bas = max(bas, c.placerPhys(q, e, d, r, x, haut, lr, etats))
		x += lr
	}
	return bas
}

// nbSites : nombre de vrais sites (sans compter « sans site »).
func nbSites(sites []string) int {
	n := len(sites)
	if n > 0 && sites[n-1] == "" {
		n--
	}
	return n
}

// groupePhys : arbres et machines sans branchement d'un site.
type groupePhys struct {
	site     string
	racines  []*appareilPhys
	sansLien []flotte.InfoMachine
	directes []flotte.InfoMachine
}

// siteArbre : site le plus présent parmi les machines de l'arbre ("" :
// aucune machine avec un site).
func (p *physique) siteArbre(r *appareilPhys) string {
	n := map[string]int{}
	var compter func(a *appareilPhys)
	compter = func(a *appareilPhys) {
		if m, ok := p.machines[a.machine]; ok && m.Site != "" {
			n[m.Site]++
		}
		for _, e := range a.enfants {
			compter(e)
		}
	}
	compter(r)
	site, best := "", 0
	for s, k := range n {
		if k > best || k == best && s < site {
			site, best = s, k
		}
	}
	return site
}

// sitesVus : sites des arbres et des machines sans branchement, triés,
// "" (sans site) en dernier.
func (p *physique) sitesVus() []string {
	vu := map[string]bool{}
	for _, r := range p.racines {
		vu[p.siteArbre(r)] = true
	}
	for _, m := range slices.Concat(p.sansLien, p.directes) {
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

// groupes : un groupe par site quand tous les sites sont montrés et
// qu'il y en a plusieurs ; sinon un seul groupe, sans cadre.
func (p *physique) groupes(site string) []groupePhys {
	sites := p.sitesVus()
	if site != "" || len(sites) <= 1 {
		return []groupePhys{{site: site, racines: p.racines, sansLien: p.sansLien, directes: p.directes}}
	}
	var out []groupePhys
	for _, s := range sites {
		g := groupePhys{site: s}
		for _, r := range p.racines {
			if p.siteArbre(r) == s {
				g.racines = append(g.racines, r)
			}
		}
		for _, m := range p.sansLien {
			if m.Site == s {
				g.sansLien = append(g.sansLien, m)
			}
		}
		for _, m := range p.directes {
			if m.Site == s {
				g.directes = append(g.directes, m)
			}
		}
		out = append(out, g)
	}
	return out
}

// placerPhys : un appareil d'infrastructure dans sa colonne (x, l), ses
// feuilles dessous, puis ses enfants d'infrastructure ; renvoie le bas.
func (c *Console) placerPhys(q *req, e etatSchema, d *dessinSchema, a *appareilPhys, x, y, l float64, etats etatsAlertes) float64 {
	nx := x + (l-largeurInfra)/2
	sous := c.sousPhys(q, a)
	classe := ""
	if a.genre == genreNonGere {
		classe = "deduit"
	}
	if e.sel == "p:"+a.cle {
		classe = strings.TrimSpace(classe + " choisi")
	}
	g := etats.gravite(a.machine)
	if g == 2 {
		classe = strings.TrimSpace(classe + " panne")
	}
	pt := point(g)
	if a.genre == genreNonGere {
		pt = "gris"
	}
	// Sans nouvelles : boîte en rouge pointillé (SPEC § 254.3) ; collecteur
	// muet : en gris (SPEC § 255.5).
	if cm, sm := etats.aspectMuet(q, a.machine); cm != "" && a.machine != "" {
		classe = strings.TrimSpace(classe + " " + cm)
		sous = sm + " · " + sous
		if cm == "releve-muet" {
			pt = "gris"
		}
	}
	nd := noeud(nx, y, largeurInfra, false, iconeGenre(a.genre), a.nom, sous, pt, classe, e.lien("p:"+a.cle, ""))
	if a.genre != genreNonGere {
		ch, ok := etats.charge[a.machine]
		nd.completer(premierNonVide(etats.ipMachine[a.machine], a.ip), ch, ok && a.machine != "")
		if a.machine != "" {
			nd.noterAlertes(etats.nb[a.machine]) // SPEC § 255.6
		}
	}
	d.Noeuds = append(d.Noeuds, nd)
	// Feuilles : tronc à gauche, puces ; le trait vers les enfants
	// d'infrastructure descend à droite (il ne coupe pas les puces).
	var feuilles, enfants []*appareilPhys
	for _, x := range a.enfants {
		if x.boite() {
			enfants = append(enfants, x)
		} else {
			feuilles = append(feuilles, x)
		}
	}
	yy := y + hNoeud + 12
	xf, lf := nx+30, largeurInfra-30-14
	reste := 0
	if len(feuilles) > maxFeuillesPhys && e.deplier != a.cle {
		reste = len(feuilles) - (maxFeuillesPhys - 1)
		feuilles = feuilles[:maxFeuillesPhys-1]
	}
	debits := e.vue == "debits"
	var ys []float64
	var classesTronc []string
	for _, f := range feuilles {
		port, _ := f.lien.portDe(a)
		// Port et vitesse à droite (séparés d'une espace : le nom garde
		// plus de place). Onglet Débits : les débits à la place (le port
		// reste dans la bulle et le volet).
		fin := strings.TrimSpace(portCourt(port) + " " + q.vitesseCourte(f.lien.vitesse))
		aide := ""
		if debits && f.lien.aDebit {
			aide = fin
			fin = q.fleches(f.lien.bas, f.lien.haut)
		}
		classesTronc = append(classesTronc, classeCable(f.lien, f, etats, debits))
		cl := ""
		switch {
		case etats.gravite(f.machine) == 2:
			cl = "panne"
		case f.lien.lent:
			cl = "lent"
		case f.genre == genreInconnu && f.machine == "":
			cl = "inconnu"
		}
		if f.lien.deduit {
			cl = strings.TrimSpace(cl + " deduit")
		}
		if debits && f.lien.occ >= seuilCharge {
			cl = strings.TrimSpace(cl + " " + niveauOcc(f.lien.occ))
		}
		if cm, _ := etats.aspectMuet(q, f.machine); cm != "" && f.machine != "" {
			cl = strings.TrimSpace(cl + " " + cm)
		}
		if e.sel == "p:"+f.cle {
			cl = strings.TrimSpace(cl + " choisi")
		}
		ys = append(ys, yy)
		pu := puce(xf, yy, lf, f.nom, fin, cl, e.lien("p:"+f.cle, ""))
		if f.machine != "" { // point d'état des machines du parc (SPEC § 254.4)
			pu = puceEtat(xf, yy, lf, f.nom, fin, etats.pointMachine(f.machine), "", cl, e.lien("p:"+f.cle, ""))
		}
		if aide != "" {
			pu.Aide += " · " + aide
		}
		d.Puces = append(d.Puces, pu)
		yy += pasPuce
	}
	if reste > 0 {
		ys = append(ys, yy)
		classesTronc = append(classesTronc, "")
		d.Puces = append(d.Puces, puce(xf, yy, lf, accorderTexteL(q.l, q.Tf("+ %d autre(s)", reste)), "", "plus", e.lien("p:"+a.cle, a.cle)))
		yy += pasPuce
	}
	if n := len(a.wifi); n > 0 {
		ys = append(ys, yy)
		classesTronc = append(classesTronc, "")
		d.Puces = append(d.Puces, puce(xf, yy, lf, accorderTexteL(q.l, q.Tf("%d client(s) Wi-Fi", n)), "", "wifi", e.lien("p:"+a.cle, "")))
		yy += pasPuce
	}
	d.Liens = append(d.Liens, tronc(nx+14, y+hNoeud, ys, hPuce, classesTronc)...)
	if len(enfants) == 0 {
		return yy
	}
	// Enfants d'infrastructure : places d'abord (centrées sous la colonne).
	var xs []float64
	cx := x
	n := 0
	for _, en := range enfants {
		le := largeurArbre(en)
		if n > 0 {
			cx += ecartInfra
		}
		xs = append(xs, cx+le/2)
		cx += le
		n++
	}
	decal := (l - (cx - x)) / 2
	for i := range xs {
		xs[i] += decal
	}
	yEnf := c.cables(d, enfants, xs, etats, debits, nx, y+hNoeud, yy, len(ys) > 0)
	bas := yEnf
	cx = x + decal
	for i, en := range enfants {
		le := largeurArbre(en)
		if i > 0 {
			cx += ecartInfra
		}
		// Ports et vitesse du lien, au-dessus de l'enfant.
		pa, pb := en.lien.portDe(a)
		etiq := portCourt(pa)
		if pb != "" {
			etiq = strings.TrimSpace(etiq + " → " + portCourt(pb))
		}
		if v := q.vitesseCourte(en.lien.vitesse); v != "" && !(debits && en.lien.aDebit) {
			etiq = strings.TrimSpace(etiq + " · " + v)
		}
		if en.lien.wifi {
			etiq = strings.TrimSpace(etiq + " · Wi-Fi")
		}
		if debits && en.lien.aDebit {
			etiq = strings.TrimSpace(etiq + " · " + q.fleches(en.lien.bas, en.lien.haut))
			if en.lien.occ >= seuilCharge {
				etiq += " · " + pctOcc(en.lien.occ)
			}
		}
		if etiq != "" {
			cl := ""
			if en.lien.lent {
				cl = "lent"
			} else if debits && en.lien.occ >= seuilCharge {
				cl = niveauOcc(en.lien.occ)
			}
			d.Textes = append(d.Textes, texteDessin{X: xs[i] + 5, Y: yEnf - 4, Texte: etiq, Classe: cl})
		}
		bas = max(bas, c.placerPhys(q, e, d, en, cx, yEnf+6, le, etats))
		cx += le
	}
	return bas
}

// pasVoie : écart entre deux câbles qui partent côte à côte.
const pasVoie = 7.0

// cables : un trait par câble vers les enfants d'infrastructure (SPEC
// § 254.2), à angles droits, chacun à sa hauteur : il garde sa couleur
// (VLAN) et son épaisseur (vitesse) d'un bout à l'autre. Les câbles
// partent du bas de la boîte, côte à côte ; si des feuilles sont dessous,
// du côté droit (un tronçon commun, neutre, descend sous les feuilles).
// À gauche comme à droite, le plus éloigné passe le plus haut : aucun
// croisement. Renvoie le haut des enfants.
func (c *Console) cables(d *dessinSchema, enfants []*appareilPhys, xs []float64, etats etatsAlertes, debits bool, nx, haut, sousFeuilles float64, partage bool) float64 {
	departs := make([]float64, len(enfants))
	for i := range departs {
		departs[i] = nx + largeurInfra - 10
	}
	if !partage {
		pas := 12.0
		if len(enfants) > 1 {
			pas = min(pas, (largeurInfra-40)/float64(len(enfants)-1))
		}
		x0 := nx + largeurInfra/2 - pas*float64(len(enfants)-1)/2
		for i := range departs {
			departs[i] = x0 + pas*float64(i)
		}
	}
	voies := make([]int, len(enfants))
	nG, nD := 0, 0
	for i := range enfants {
		if xs[i] < departs[i]-0.5 {
			voies[i] = nG
			nG++
		}
	}
	for i := len(enfants) - 1; i >= 0; i-- {
		if xs[i] > departs[i]+0.5 {
			voies[i] = nD
			nD++
		}
	}
	y0 := sousFeuilles + 4
	yEnf := y0 + float64(max(nG, nD, 1)-1)*pasVoie + 30
	if partage {
		bas := y0 + float64(max(nG, nD, 1)-1)*pasVoie
		d.Liens = append(d.Liens, lienDessin{D: fmt.Sprintf("M%.1f %.1f V%.1f", departs[0], haut, bas)})
	}
	for i, en := range enfants {
		cl := classeCable(en.lien, en, etats, debits)
		voie := y0 + float64(voies[i])*pasVoie
		switch {
		case math.Abs(xs[i]-departs[i]) < 0.5:
			d.Liens = append(d.Liens, lienDessin{D: fmt.Sprintf("M%.1f %.1f V%.1f", departs[i], haut, yEnf), Classe: cl})
		case partage:
			d.Liens = append(d.Liens, lienDessin{D: fmt.Sprintf("M%.1f %.1f H%.1f V%.1f", departs[i], voie, xs[i], yEnf), Classe: cl})
		default:
			d.Liens = append(d.Liens, lienDessin{D: fmt.Sprintf("M%.1f %.1f V%.1f H%.1f V%.1f", departs[i], haut, voie, xs[i], yEnf), Classe: cl})
		}
	}
	return yEnf
}

// classeCable : style complet d'un câble vers enfant : lien (déduit,
// Wi-Fi, lent, débit), épaisseur selon la vitesse, couleur du VLAN (pas
// dans l'onglet Débits : la couleur y dit l'occupation), rouge pointillé
// si l'appareil est muet.
func classeCable(l *lienPhys, enfant *appareilPhys, etats etatsAlertes, debits bool) string {
	cl := []string{classeLien(l), classeVitesse(l.vitesse)}
	if !debits {
		if l.trunk {
			cl = append(cl, "trunk")
		} else if v := etats.palette.classe(l.vlan); v != "" {
			cl = append(cl, "vlan", v)
		}
	}
	switch {
	case etats.muettes[enfant.machine]:
		cl = append(cl, "muette")
	case etats.grises[enfant.machine]:
		cl = append(cl, "releve-muet")
	}
	if c := strings.TrimPrefix(etats.choisi, "p:"); c != "" && c == enfant.cle {
		cl = append(cl, "choisi") // câble de l'élément choisi (SPEC § 255.8)
	}
	return strings.TrimSpace(strings.Join(strings.Fields(strings.Join(cl, " ")), " "))
}

// classeLien : style du trait d'un lien.
func classeLien(l *lienPhys) string {
	var cl []string
	if l.deduit {
		cl = append(cl, "deduit")
	}
	if l.wifi {
		cl = append(cl, "wifi")
	}
	if l.lent {
		cl = append(cl, "lent")
	}
	// Onglet Débits : couleur selon l'occupation (le lien lent reste orange).
	if n := niveauOcc(l.occ); l.aDebit && n != "" && !l.lent {
		cl = append(cl, n)
	}
	return strings.Join(cl, " ")
}

// sousPhys : sous-titre d'un appareil d'infrastructure.
func (c *Console) sousPhys(q *req, a *appareilPhys) string {
	var m []string
	switch a.genre {
	case genreRouteur:
		m = append(m, q.T("routeur"))
	case genreBorne:
		m = append(m, q.T("borne Wi-Fi"))
	case genreNonGere:
		m = append(m, q.T("déduit"))
	case genreSwitch:
		m = append(m, q.T("switch"))
	case genreHote:
		if a.machine != "" {
			m = append(m, q.T("hôte de VM"))
		} else {
			m = append(m, q.T("déduit"))
		}
	case genreTelephone:
		m = append(m, q.T("téléphone IP"))
	case genrePoste:
		m = append(m, q.T("poste de travail"))
	case genreServeur:
		if a.machine != "" {
			m = append(m, q.T("machine du parc"))
		} else {
			m = append(m, q.T("appareil"))
		}
	default:
		m = append(m, q.T("appareil inconnu"))
	}
	switch a.source {
	case "snmp":
		m = append(m, "SNMP")
	case "unifi":
		m = append(m, "UniFi")
	case "lldp", "cdp":
		m = append(m, q.T("vu par")+" "+strings.ToUpper(a.source))
	}
	n := 0
	for _, e := range a.enfants {
		if !e.boite() {
			n++
		}
	}
	if n > 0 {
		m = append(m, accorderTexteL(q.l, q.Tf("%d appareil(s)", n)))
	}
	return strings.Join(m, " · ")
}

// zoneSansLien : machines du parc dont le branchement n'est pas connu.
func (c *Console) zoneSansLien(q *req, e etatSchema, d *dessinSchema, sansLien []flotte.InfoMachine, x0, lz, y float64, etats etatsAlertes) float64 {
	if len(sansLien) == 0 {
		return y - 24
	}
	titre := strings.ToUpper(accorderTexteL(q.l, q.Tf("Branchement inconnu (%d)", len(sansLien))))
	return c.zoneMachines(q, e, d, titre, sansLien, nil, x0, lz, y, etats)
}

// zoneDirectes : machines en accès Internet direct (VPS) ; onglet Débits :
// le débit de leur carte (route par défaut) à droite.
func (c *Console) zoneDirectes(q *req, e etatSchema, d *dessinSchema, p *physique, ms []flotte.InfoMachine, x0, lz, y float64, etats etatsAlertes, debits bool) float64 {
	if len(ms) == 0 {
		return y - 24
	}
	fin := func(m flotte.InfoMachine) (string, string) {
		l := p.liensDirects[m.Nom]
		if !debits || l == nil || !l.aDebit {
			return "", ""
		}
		cl := ""
		if l.occ >= seuilCharge {
			cl = niveauOcc(l.occ)
		}
		return q.fleches(l.bas, l.haut), cl
	}
	titre := strings.ToUpper(accorderTexteL(q.l, q.Tf("Accès Internet direct (%d)", len(ms))))
	return c.zoneMachines(q, e, d, titre, ms, fin, x0, lz, y, etats)
}

// zoneMachines : cadre titré de puces de machines (fin : texte et classe
// à droite de chaque puce, nil : rien).
func (c *Console) zoneMachines(q *req, e etatSchema, d *dessinSchema, titre string, ms []flotte.InfoMachine, fin func(flotte.InfoMachine) (string, string), x0, lz, y float64, etats etatsAlertes) float64 {
	const l, ecart = 210.0, 12.0
	parLigne := max(1, int((lz-24+ecart)/(l+ecart)))
	n, plus := len(ms), 0
	if n > maxSeules { // la dernière puce dit combien d'autres il y a
		n, plus = maxSeules-1, len(ms)-(maxSeules-1)
	}
	places := n
	if plus > 0 {
		places++
	}
	lignes := (places + parLigne - 1) / parLigne
	h := 34 + float64(lignes)*pasPuce + 8
	d.Zones = append(d.Zones, zoneDessin{X: x0, Y: y, L: lz, H: h, Titre: titre})
	for i := 0; i < n; i++ {
		m := ms[i]
		cl, texte := "", ""
		if etats.gravite(m.Nom) == 2 {
			cl = "panne"
		}
		if fin != nil {
			var c2 string
			texte, c2 = fin(m)
			cl = strings.TrimSpace(cl + " " + c2)
		}
		if cm, _ := etats.aspectMuet(q, m.Nom); cm != "" {
			cl = strings.TrimSpace(cl + " " + cm)
		}
		if e.sel == "m:"+m.Nom {
			cl = strings.TrimSpace(cl + " choisi")
		}
		// Point d'état et adresse (SPEC § 254.4) ; onglet Débits : le débit.
		d.Puces = append(d.Puces, puceEtat(x0+12+float64(i%parLigne)*(l+ecart), y+34+float64(i/parLigne)*pasPuce, l, m.Nom, texte,
			etats.pointMachine(m.Nom), etats.ipMachine[m.Nom], cl, e.lien("m:"+m.Nom, "")))
	}
	if plus > 0 {
		d.Puces = append(d.Puces, puce(x0+12+float64(n%parLigne)*(l+ecart), y+34+float64(n/parLigne)*pasPuce, l, q.Tf("+ %d autres", plus), "›", "plus", "/machines"))
	}
	return y + h
}

// voletPhysique : détail d'un appareil (p:<clé>) ou d'une machine (m:<nom>).
func (c *Console) voletPhysique(q *req, e etatSchema, p *physique, etats etatsAlertes) *voletSchema {
	cle, ok := strings.CutPrefix(e.sel, "p:")
	if !ok {
		if nom, ok := strings.CutPrefix(e.sel, "m:"); ok {
			cle = "m:" + nom
		}
	}
	a := p.parCle[cle]
	if a == nil {
		return c.voletDirecte(q, p, strings.TrimPrefix(cle, "m:"), etats)
	}
	v := &voletSchema{Titre: a.nom, Sous: c.sousPhys(q, a)}
	if e.vue != "debits" {
		v.Facade = c.facadeSwitch(q, p, a, etats, func(cle string) string { return e.lien("p:"+cle, "") })
	}
	if a.machine != "" {
		pa, cl := q.pastilleMachine(etats, a.machine)
		v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("État"), Pastille: pa, Classe: cl})
	}
	if a.parent != nil {
		pMoi, pParent := a.lien.portDe(a)
		val := a.parent.nom
		if pParent != "" {
			val += " · " + pParent
		}
		if s := q.vitesseCourte(a.lien.vitesse); s != "" {
			val += " · " + s + "bit/s"
		}
		if a.lien.wifi {
			val += " · Wi-Fi"
		}
		lp := ligneVolet{Nom: q.T("Branché sur"), Valeur: val, Lien: e.lien("p:"+a.parent.cle, "")}
		if a.lien.lent {
			lp.Pastille, lp.Classe = q.T("plus lent que d'habitude"), "attention"
		}
		v.Lignes = append(v.Lignes, lp)
		if pMoi != "" {
			v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("Son port"), Valeur: pMoi})
		}
		src := map[string]string{"lldp": "LLDP", "cdp": "CDP", "unifi": "UniFi", "mac": q.T("table des MAC du switch"),
			"hote": q.T("hôte des VM (vue Hébergement)")}[a.lien.source]
		if a.lien.deduit {
			src += " (" + q.T("déduit") + ")"
		}
		v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("Vu par"), Valeur: src})
	}
	if a.parent == nil && len(a.enfants) == 0 && a.machine != "" {
		v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("Branché sur"), Pastille: q.T("inconnu"), Classe: "attention",
			Valeur: q.Tf("donner le nom « %s » à son adresse côté LAN dans l'IPAM (ou en alias dans UniFi) pour le relier à son switch", a.machine)})
	}
	if a.ip != "" {
		v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("Adresse"), Valeur: a.ip, Mono: true})
	}
	if a.mac != "" {
		v.Lignes = append(v.Lignes, ligneVolet{Nom: "MAC", Valeur: a.mac, Mono: true})
	}
	// Ports et appareils branchés dessous.
	if len(a.enfants) > 0 {
		v.ListeTitre = accorderTexteL(q.l, q.Tf("Branchés dessus (%d)", len(a.enfants)))
		for i, en := range a.enfants {
			if i >= 40 {
				v.Plus = accorderTexteL(q.l, q.Tf("+ %d autre(s)", len(a.enfants)-40))
				break
			}
			port, _ := en.lien.portDe(a)
			el := elementVolet{A: en.nom, B: strings.TrimSpace(port + " " + q.vitesseCourte(en.lien.vitesse)), Lien: e.lien("p:"+en.cle, "")}
			if e.vue == "debits" && en.lien.aDebit {
				el.B, el.B2 = portCourt(port), q.fleches(en.lien.bas, en.lien.haut)
			}
			switch {
			case en.lien.lent:
				el.Pastille, el.Classe = q.T("lent"), "attention"
			case e.vue == "debits" && en.lien.aDebit && en.lien.occ >= 0:
				el.Pastille, el.Classe = pctOcc(en.lien.occ), pastilleOcc(en.lien.occ)
			case en.lien.deduit:
				el.Pastille = q.T("déduit")
			}
			v.Liste = append(v.Liste, el)
		}
	} else if len(a.wifi) > 0 {
		v.ListeTitre = accorderTexteL(q.l, q.Tf("Clients Wi-Fi (%d)", len(a.wifi)))
		ws := slices.Clone(a.wifi)
		sort.Strings(ws)
		for i, w := range ws {
			if i >= 40 {
				v.Plus = accorderTexteL(q.l, q.Tf("+ %d autre(s)", len(ws)-40))
				break
			}
			v.Liste = append(v.Liste, elementVolet{A: w})
		}
	}
	if a.machine != "" {
		v.Boutons = []choixSchema{{Nom: q.T("Ouvrir la fiche"), Lien: "/machines/" + url.PathEscape(a.machine)}}
	}
	return v
}

// regleLienLent : règle par défaut « lien plus lent que prévu » (SPEC § 214.6).
const regleLienLent = "LienPlusLent"

// voletDirecte : machine en accès Internet direct (VPS) ; nil : autre.
func (c *Console) voletDirecte(q *req, p *physique, nom string, etats etatsAlertes) *voletSchema {
	i := slices.IndexFunc(p.directes, func(m flotte.InfoMachine) bool { return m.Nom == nom })
	if i < 0 {
		return nil
	}
	m := p.directes[i]
	v := &voletSchema{Titre: m.Nom, Sous: q.T("machine du parc")}
	pa, cl := q.pastilleMachine(etats, m.Nom)
	v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("État"), Pastille: pa, Classe: cl},
		ligneVolet{Nom: q.T("Accès"), Valeur: q.T("Internet direct : adresse publique sur sa route par défaut (VPS, hébergeur)")})
	if m.Site != "" {
		v.Lignes = append(v.Lignes, ligneVolet{Nom: q.T("Site"), Valeur: m.Site})
	}
	v.Boutons = append(v.Boutons, choixSchema{Nom: q.T("Ouvrir la fiche"), Lien: "/machines/" + url.PathEscape(m.Nom)})
	return v
}
