// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/netip"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/ipam"
)

// Vue physique : reconnaître un appareil vu par plusieurs sources (LLDP,
// UniFi, SNMP, IPAM) sans confondre deux appareils qui portent le même nom
// (deux « raspberrypi », deux « USW Flex Mini »).
//
// Un appareil a souvent plusieurs adresses MAC (une par port) : deux
// adresses différentes ne prouvent rien quand elles viennent de deux sources
// différentes (châssis LLDP et contrôleur UniFi). Le nom suffit alors, comme
// avant. Mais une même source donne toujours la même adresse au même
// appareil : si elle en donne deux, ce sont deux appareils.

// Sources qui donnent à chaque appareil une adresse MAC officielle.
const (
	officielUniFi = "unifi" // contrôleur UniFi (équipements et clients)
	officielLLDP  = "lldp"  // châssis LLDP d'un équipement d'infrastructure
)

// identite : ce qu'une source dit d'un appareil. officiel : source de
// l'adresse mac (vide : adresse quelconque, elle ne prouve rien) ;
// equipement : équipement réseau UniFi, dont l'adresse est unique.
type identite struct {
	mac, nom, ip string
	officiel     string
	equipement   bool
}

// ecartVoisines : écart d'adresses entre deux cartes réseau d'un même
// appareil (cartes à 2, 4 ou 8 ports).
const ecartVoisines = 8

// macsVoisines : mêmes 5 premiers octets et derniers octets proches.
func macsVoisines(a, b string) bool {
	if len(a) != 17 || len(b) != 17 || a[:15] != b[:15] {
		return false
	}
	x, err1 := strconv.ParseInt(a[15:], 16, 16)
	y, err2 := strconv.ParseInt(b[15:], 16, 16)
	return err1 == nil && err2 == nil && max(x-y, y-x) < ecartVoisines
}

// autreQue : la source de id a déjà donné une autre adresse à l'appareil a :
// même nom, mais deux appareils. Deux clients aux adresses voisines sont un
// seul appareil à plusieurs cartes (NAS, serveur) ; deux équipements UniFi,
// jamais (des switchs achetés ensemble ont des adresses qui se suivent).
func (a *appareilPhys) autreQue(id identite) bool {
	m, connue := macNorm(id.mac), a.officielles[id.officiel]
	if id.officiel == "" || m == "" || connue == "" || m == connue {
		return false
	}
	return id.equipement || a.equipement || !macsVoisines(m, connue)
}

// noterIdentite : adresse officielle de l'appareil (la première gardée).
func (a *appareilPhys) noterIdentite(id identite) {
	if m := macNorm(id.mac); m != "" && id.officiel != "" && a.officielles[id.officiel] == "" {
		if a.officielles == nil {
			a.officielles = map[string]string{}
		}
		a.officielles[id.officiel] = m
	}
	a.equipement = a.equipement || id.equipement
}

// suffixesLocaux : domaines des réseaux locaux. « nas.local » (annonce
// Bonjour) et « nas.lan » (DHCP) sont le même appareil.
var suffixesLocaux = []string{".home.arpa", ".localdomain", ".local", ".lan", ".home", ".internal", ".intranet"}

// nomEntier : nom comparable en entier (minuscules, sans domaine local).
func nomEntier(s string) string {
	s = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".")
	for _, f := range suffixesLocaux {
		if x, ok := strings.CutSuffix(s, f); ok && x != "" {
			return x
		}
	}
	return s
}

// memeNom : deux noms du même appareil. « web » est la forme courte de
// « web.maison.fr », mais « Sw.salon » et « Sw.bureau », ou « USW Flex 2.5G
// 5 » et « USW Flex 2.5G 8 », ne sont pas le même appareil : quand les deux
// noms ont un point, ils sont comparés en entier. Un nom avec une espace
// n'est pas un nom de domaine : il n'a pas de forme courte.
func memeNom(a, b string) bool {
	x, y := nomEntier(a), nomEntier(b)
	if x == "" || y == "" {
		return false
	}
	if x == y {
		return true
	}
	if len(x) > len(y) {
		x, y = y, x // x : le plus court
	}
	return !strings.Contains(x, ".") && !strings.Contains(y, " ") && strings.HasPrefix(y, x+".")
}

// nomsMachines : machines du parc à retrouver par leur nom.
type nomsMachines map[string][]string // cleNom → machines

func (n nomsMachines) ajouter(machine string) {
	k := cleNom(machine)
	n[k] = append(n[k], machine)
}

// trouver : la machine de ce nom. Le nom entier d'abord, puis la forme
// courte ; "" si aucune, ou si plusieurs conviennent (on ne devine pas).
func (n nomsMachines) trouver(nom string) string {
	entiers, courts := "", ""
	nbE, nbC := 0, 0
	for _, m := range n[cleNom(nom)] {
		if strings.EqualFold(strings.TrimSpace(nom), m) {
			return m
		}
		if nomEntier(m) == nomEntier(nom) {
			entiers, nbE = m, nbE+1
		} else if memeNom(m, nom) {
			courts, nbC = m, nbC+1
		}
	}
	switch {
	case nbE == 1:
		return entiers
	case nbE == 0 && nbC == 1:
		return courts
	}
	return ""
}

// memeMoment : deux lignes de l'IPAM vues à moins d'une heure d'écart sont
// aussi récentes l'une que l'autre (les sources ne passent pas en même temps).
const memeMoment = time.Hour

// noterIPAM : adresses de l'IPAM, pour reconnaître un appareil par sa MAC ou
// son IP et pour le nommer. Une adresse IP passe d'un appareil à l'autre au
// fil des baux DHCP et l'IPAM garde les anciennes lignes : seule la plus
// récente dit à qui elle est.
func (p *physique) noterIPAM(d *ipam.Donnees) {
	if d == nil {
		return
	}
	recente := map[netip.Addr]time.Time{} // IP → sa ligne la plus récente
	ipPrises := map[netip.Addr]bool{}
	proprio := map[string]ipam.Adresse{} // MAC → ligne la plus récente qui donne sa machine
	for _, a := range d.Toutes() {       // par adresse, la plus récente d'abord
		mac := macNorm(a.MAC)
		machine := p.machineIPAM(a)
		if _, vue := recente[a.IP]; !vue && !a.Libre {
			recente[a.IP] = a.Derniere
			// Donnée depuis à un autre appareil : elle n'est plus à la
			// machine muette qui la portait.
			if m, ok := p.machines[p.ipParc[a.IP.String()]]; ok && m.VuLe > 0 && a.Derniere.Sub(time.Unix(m.VuLe, 0)) > memeMoment {
				delete(p.ipParc, a.IP.String())
			}
		}
		if t, vue := recente[a.IP]; vue && machine != "" && t.Sub(a.Derniere) <= memeMoment && !ipPrises[a.IP] {
			ipPrises[a.IP] = true
			p.ipParc[a.IP.String()] = machine
		}
		if mac == "" {
			continue
		}
		p.ipam[mac] = meilleureLigne(p.ipam[mac], a)
		if x, deja := proprio[mac]; machine != "" && (!deja || a.Derniere.After(x.Derniere)) {
			proprio[mac] = a
			p.macParc[mac] = machine
		}
	}
}

// machineIPAM : machine du parc d'une ligne de l'IPAM ("" : aucune).
func (p *physique) machineIPAM(a ipam.Adresse) string {
	if a.Machine != "" {
		if _, ok := p.machines[a.Machine]; ok {
			return a.Machine
		}
		return ""
	}
	// Adresse nommée comme une machine du parc (nom saisi dans l'IPAM, alias
	// UniFi) : c'est elle. Relie un équipement sans agent (OPNsense par
	// Telegraf) à son port de switch.
	for _, n := range []string{a.Nom, a.NomSaisi} {
		if m := p.parNom.trouver(n); m != "" {
			return m
		}
	}
	return ""
}

// meilleureLigne : ligne de l'IPAM qui décrit le mieux un appareil parmi ses
// adresses : encore vue, puis IPv4 (plus courte à lire), puis la plus
// récente. Le nom de l'autre ligne est repris si elle n'en a pas.
func meilleureLigne(x, y ipam.Adresse) ipam.Adresse {
	if !x.IP.IsValid() {
		return y
	}
	mieux := y.Derniere.After(x.Derniere)
	if x.IP.Is4() != y.IP.Is4() {
		mieux = y.IP.Is4()
	}
	if x.Libre != y.Libre {
		mieux = x.Libre
	}
	if mieux {
		x, y = y, x
	}
	if x.Nom == "" {
		x.Nom = y.Nom
	}
	return x
}

// noterDerniereIP : dernière adresse de chaque machine du parc ; deux
// machines avec la même : celle vue le plus récemment.
func (p *physique) noterDerniereIP(m flotte.InfoMachine) {
	if m.DerniereIP == "" {
		return
	}
	if autre, ok := p.machines[p.ipParc[m.DerniereIP]]; !ok || m.VuLe >= autre.VuLe {
		p.ipParc[m.DerniereIP] = m.Nom
	}
}
