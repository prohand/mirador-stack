// SPDX-License-Identifier: GPL-3.0-or-later

package snmp

import (
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"

	"github.com/gosnmp/gosnmp"

	"mirador-stack/internal/agent/metrics"
)

// Topologie : tables **standard** de la vue physique du schéma réseau
// (SPEC § 214.6), lues seulement si le serveur le demande (module « Schéma
// réseau » actif), au plus toutes les 5 min. Aucune table propre à une
// marque, sauf CDP (Cisco) lu en plus de LLDP :
//
//	LLDP-MIB (IEEE 802.1AB-2005, 1.0.8802.1.1.2) et LLDP-V2-MIB
//	  (802.1AB-2009, 1.3.111.2.802.1.1.13) : voisins de chaque port ;
//	CISCO-CDP-MIB : voisins des équipements Cisco sans LLDP ;
//	BRIDGE-MIB et Q-BRIDGE-MIB : table des MAC (quelle adresse sur quel
//	  port), pour placer les appareils sans LLDP (PC, caméras…) ;
//	IF-MIB : type, adresse MAC et description des ports ;
//	SNMPv2-MIB : nom et description de l'équipement.
//
// Séries envoyées (job="snmp", instance = l'équipement) :
//
//	mirador_topo_equipement_info{chassis,nom,description}            1
//	mirador_topo_port_info{ifIndex,ifName,alias,type,mac}            1
//	mirador_topo_voisin_info{source,ifIndex,ifName,chassis,port,
//	                         port_desc,nom,adresse}                  capacités (bits ci-dessous)
//	mirador_topo_port_macs{ifIndex,ifName}                           nombre de MAC apprises
//	mirador_topo_mac_info{ifIndex,ifName,mac,vlan}                   1 (ports d'au plus maxMACsPort MAC)
//	mirador_topo_port_vlan{ifIndex,ifName,vlan}                      1 : VLAN non tagué du port (PVID)
//	mirador_topo_port_tagues{ifIndex,ifName}                         VLAN tagués du port (trunk ; absent si 0)
//	mirador_topo_incomplet                                           1 si une table a été coupée
//
// Capacités d'un voisin (valeur de mirador_topo_voisin_info), communes à
// LLDP et CDP : 1 switch, 2 routeur, 4 borne Wi-Fi, 8 téléphone, 16 poste.
const (
	CapSwitch    = 1
	CapRouteur   = 2
	CapWiFi      = 4
	CapTelephone = 8
	CapPoste     = 16
)

// Bornes de la topologie.
const (
	// maxMACsPort : au-delà, un port est un lien vers un autre switch :
	// seul le nombre de MAC est envoyé (pas la liste).
	maxMACsPort = 32
	// maxReponsesTopologie : réponses SNMP lues au plus pour la topologie.
	maxReponsesTopologie = 20000
)

// OID des tables lues.
const (
	oidSysDescr       = "1.3.6.1.2.1.1.1.0"
	oidSysName        = "1.3.6.1.2.1.1.5.0"
	oidIfDescr        = "1.3.6.1.2.1.2.2.1.2"
	oidIfType         = "1.3.6.1.2.1.2.2.1.3"
	oidIfPhysAddress  = "1.3.6.1.2.1.2.2.1.6"
	oidIfName         = "1.3.6.1.2.1.31.1.1.1.1"
	oidIfAlias        = "1.3.6.1.2.1.31.1.1.1.18"
	oidLldpLocChassis = "1.0.8802.1.1.2.1.3.2.0"
	oidLldpLocSubtype = "1.0.8802.1.1.2.1.3.1.0"
	oidLldpLocPort    = "1.0.8802.1.1.2.1.3.7.1" // .2 subtype, .3 id, .4 desc
	oidLldpRem        = "1.0.8802.1.1.2.1.4.1.1" // index temps.port.n
	oidLldpRemMan     = "1.0.8802.1.1.2.1.4.2.1.3"
	oidLldpV2Rem      = "1.3.111.2.802.1.1.13.1.4.1.1" // index temps.ifIndex.mac.n
	oidCdpCache       = "1.3.6.1.4.1.9.9.23.1.2.1.1"   // index ifIndex.n
	oidBasePortIf     = "1.3.6.1.2.1.17.1.4.1.2"
	oidDot1qFdbPort   = "1.3.6.1.2.1.17.7.1.2.2.1.2" // index vlan.mac
	oidDot1qFdbStatus = "1.3.6.1.2.1.17.7.1.2.2.1.3"
	oidDot1dFdbPort   = "1.3.6.1.2.1.17.4.3.1.2" // index mac
	oidDot1dFdbStatus = "1.3.6.1.2.1.17.4.3.1.3"
	// Q-BRIDGE-MIB, VLAN des ports (SPEC § 254.7) : PVID de chaque port du
	// pont, et pour chaque VLAN la liste des ports membres (PortList : un
	// bit par port du pont, bit de poids fort de l'octet 0 = port 1) et
	// celle des ports où il n'est pas tagué.
	oidDot1qPvid          = "1.3.6.1.2.1.17.7.1.4.5.1.1"
	oidDot1qStaticEgress  = "1.3.6.1.2.1.17.7.1.4.3.1.2"
	oidDot1qStaticNonTags = "1.3.6.1.2.1.17.7.1.4.3.1.4"
)

// voisin : un voisin vu sur un port, quelle que soit la source.
type voisin struct {
	source, ifIndex         string
	chassis, port, portDesc string
	nom, adresse            string
	caps                    int
}

// releveTopo : état d'un relevé de topologie (budget, ports connus).
type releveTopo struct {
	src         Source
	budget      int
	incomplet   bool
	noms        map[string]string // ifIndex → ifName (ou ifDescr)
	portsPont   map[string]string // port du pont (BRIDGE-MIB) → ifIndex
	portsPontOK bool
}

// colonne : valeurs d'une colonne, par index (ce qui suit la racine).
func (r *releveTopo) colonne(racine string) map[string]gosnmp.SnmpPDU {
	v, err := marcherBorne(r.src, racine, min(maxLignesTable, r.budget))
	r.budget -= len(v)
	if err != nil {
		r.incomplet = true
	}
	out := make(map[string]gosnmp.SnmpPDU, len(v))
	for _, pdu := range v {
		if idx, ok := strings.CutPrefix(strings.TrimPrefix(pdu.Name, "."), racine+"."); ok {
			out[idx] = pdu
		}
	}
	return out
}

// Topologie lit les tables standard et ajoute les séries au lot. Une table
// absente (équipement sans LLDP, sans table des MAC…) n'est pas une
// erreur : l'équipement donne ce qu'il a.
func Topologie(src Source, b *metrics.Batch) {
	r := &releveTopo{src: src, budget: maxReponsesTopologie, noms: map[string]string{}}
	r.equipement(b)
	r.ports(b)
	voisins := r.lldp()
	if len(voisins) == 0 {
		voisins = r.lldpV2()
	}
	voisins = append(voisins, r.cdp()...)
	for _, v := range voisins {
		b.Add("mirador_topo_voisin_info", float64(v.caps), metrics.L("source", v.source), metrics.L("ifIndex", v.ifIndex),
			metrics.L("ifName", r.noms[v.ifIndex]), metrics.L("chassis", v.chassis), metrics.L("port", v.port),
			metrics.L("port_desc", v.portDesc), metrics.L("nom", v.nom), metrics.L("adresse", v.adresse))
	}
	r.macs(b)
	r.vlans(b)
	incomplet := 0.0
	if r.incomplet {
		incomplet = 1
	}
	b.Add("mirador_topo_incomplet", incomplet)
}

// equipement : nom, description et identifiant LLDP de l'équipement.
func (r *releveTopo) equipement(b *metrics.Batch) {
	pkt, err := r.src.Get([]string{oidSysName, oidSysDescr, oidLldpLocSubtype, oidLldpLocChassis})
	if err != nil || pkt == nil {
		r.incomplet = true
		return
	}
	val := map[string]gosnmp.SnmpPDU{}
	for _, p := range pkt.Variables {
		val[strings.TrimPrefix(p.Name, ".")] = p
	}
	sous := entier(val[oidLldpLocSubtype].Value)
	chassis := identifiant(sous, octets(val[oidLldpLocChassis].Value))
	nom, desc := texte(val[oidSysName].Value), texte(val[oidSysDescr].Value)
	if chassis == "" && nom == "" {
		return
	}
	b.Add("mirador_topo_equipement_info", 1, metrics.L("chassis", chassis), metrics.L("nom", nom), metrics.L("description", desc))
}

// ports : nom, type, adresse MAC et description de chaque port.
func (r *releveTopo) ports(b *metrics.Batch) {
	for idx, p := range r.colonne(oidIfName) {
		r.noms[idx] = texte(p.Value)
	}
	if len(r.noms) == 0 { // pas d'ifXTable (vieux équipement) : ifDescr
		for idx, p := range r.colonne(oidIfDescr) {
			r.noms[idx] = texte(p.Value)
		}
	}
	types := r.colonne(oidIfType)
	macs := r.colonne(oidIfPhysAddress)
	alias := r.colonne(oidIfAlias)
	idx := make([]string, 0, len(types))
	for i := range types {
		idx = append(idx, i)
	}
	sort.Strings(idx)
	for _, i := range idx {
		b.Add("mirador_topo_port_info", 1, metrics.L("ifIndex", i), metrics.L("ifName", r.noms[i]),
			metrics.L("alias", texte(alias[i].Value)), metrics.L("type", strconv.Itoa(entier(types[i].Value))),
			metrics.L("mac", mac(octets(macs[i].Value))))
	}
}

// pont : port du pont (BRIDGE-MIB) → ifIndex, lu une fois.
func (r *releveTopo) pont() map[string]string {
	if !r.portsPontOK {
		r.portsPontOK = true
		r.portsPont = map[string]string{}
		for i, p := range r.colonne(oidBasePortIf) {
			if n := entier(p.Value); n > 0 {
				r.portsPont[i] = strconv.Itoa(n)
			}
		}
	}
	return r.portsPont
}

// portLLDP : ifIndex d'un numéro de port LLDP local. La norme laisse le
// choix au constructeur (ifIndex, port du pont, numéro à lui) : on essaie
// le nom du port (lldpLocPortId / lldpLocPortDesc = ifName ou ifDescr),
// puis le port du pont, puis le numéro tel quel s'il existe comme ifIndex.
func (r *releveTopo) portLLDP(num string, locaux map[string][2]string) string {
	if l, ok := locaux[num]; ok {
		for _, texteLocal := range l {
			if texteLocal == "" {
				continue
			}
			for i, n := range r.noms {
				if strings.EqualFold(n, texteLocal) {
					return i
				}
			}
		}
	}
	if i, ok := r.pont()[num]; ok {
		if _, connu := r.noms[i]; connu {
			return i
		}
	}
	if _, connu := r.noms[num]; connu {
		return num
	}
	return num
}

// lldp : voisins LLDP (LLDP-MIB, 802.1AB-2005).
func (r *releveTopo) lldp() []voisin {
	sousChassis := r.colonne(oidLldpRem + ".4")
	if len(sousChassis) == 0 {
		return nil // pas de LLDP (ou désactivé) : rien de plus à lire
	}
	chassis := r.colonne(oidLldpRem + ".5")
	sousPort := r.colonne(oidLldpRem + ".6")
	ports := r.colonne(oidLldpRem + ".7")
	descs := r.colonne(oidLldpRem + ".8")
	noms := r.colonne(oidLldpRem + ".9")
	caps := r.colonne(oidLldpRem + ".12")
	// Ports locaux : numéro → (id, description), pour trouver l'ifIndex.
	locaux := map[string][2]string{}
	idLoc, descLoc := r.colonne(oidLldpLocPort+".3"), r.colonne(oidLldpLocPort+".4")
	for n, p := range idLoc {
		locaux[n] = [2]string{texte(p.Value), texte(descLoc[n].Value)}
	}
	// Adresses de gestion : dans l'index (temps.port.n.type.longueur.octets).
	adresses := map[string]string{}
	for idx := range r.colonne(oidLldpRemMan) {
		ch := strings.Split(idx, ".")
		if len(ch) < 9 || ch[3] != "1" || ch[4] != "4" { // IPv4 seulement
			continue
		}
		cle := ch[1] + "." + ch[2]
		if _, deja := adresses[cle]; !deja {
			adresses[cle] = strings.Join(ch[5:9], ".")
		}
	}
	var out []voisin
	for idx, sc := range sousChassis {
		ch := strings.Split(idx, ".")
		if len(ch) != 3 {
			continue
		}
		cle := ch[1] + "." + ch[2]
		out = append(out, voisin{source: "lldp", ifIndex: r.portLLDP(ch[1], locaux),
			chassis:  identifiant(entier(sc.Value), octets(chassis[idx].Value)),
			port:     identifiantPort(entier(sousPort[idx].Value), octets(ports[idx].Value)),
			portDesc: texte(descs[idx].Value), nom: texte(noms[idx].Value), adresse: adresses[cle],
			caps: capsLLDP(octets(caps[idx].Value))})
	}
	trierVoisins(out)
	return out
}

// lldpV2 : voisins LLDP (LLDP-V2-MIB, 802.1AB-2009), pour les équipements
// qui n'ont que la version 2. Index : temps.ifIndex.mac.n (le port local
// est directement l'ifIndex).
func (r *releveTopo) lldpV2() []voisin {
	sousChassis := r.colonne(oidLldpV2Rem + ".5")
	if len(sousChassis) == 0 {
		return nil
	}
	chassis := r.colonne(oidLldpV2Rem + ".6")
	sousPort := r.colonne(oidLldpV2Rem + ".7")
	ports := r.colonne(oidLldpV2Rem + ".8")
	descs := r.colonne(oidLldpV2Rem + ".9")
	noms := r.colonne(oidLldpV2Rem + ".10")
	caps := r.colonne(oidLldpV2Rem + ".13")
	var out []voisin
	for idx, sc := range sousChassis {
		ch := strings.Split(idx, ".")
		if len(ch) != 4 {
			continue
		}
		out = append(out, voisin{source: "lldp", ifIndex: ch[1],
			chassis:  identifiant(entier(sc.Value), octets(chassis[idx].Value)),
			port:     identifiantPort(entier(sousPort[idx].Value), octets(ports[idx].Value)),
			portDesc: texte(descs[idx].Value), nom: texte(noms[idx].Value), caps: capsLLDP(octets(caps[idx].Value))})
	}
	trierVoisins(out)
	return out
}

// cdp : voisins CDP (CISCO-CDP-MIB), index ifIndex.n.
func (r *releveTopo) cdp() []voisin {
	ids := r.colonne(oidCdpCache + ".6")
	if len(ids) == 0 {
		return nil
	}
	typesAdr := r.colonne(oidCdpCache + ".3")
	adrs := r.colonne(oidCdpCache + ".4")
	ports := r.colonne(oidCdpCache + ".7")
	caps := r.colonne(oidCdpCache + ".9")
	var out []voisin
	for idx, id := range ids {
		ch := strings.Split(idx, ".")
		if len(ch) != 2 {
			continue
		}
		adresse := ""
		if a := octets(adrs[idx].Value); entier(typesAdr[idx].Value) == 1 && len(a) == 4 {
			adresse = netip.AddrFrom4([4]byte(a)).String()
		}
		nom := texte(id.Value)
		out = append(out, voisin{source: "cdp", ifIndex: ch[0], chassis: nom, port: texte(ports[idx].Value),
			nom: nom, adresse: adresse, caps: capsCDP(octets(caps[idx].Value))})
	}
	trierVoisins(out)
	return out
}

// macs : table des MAC du pont (Q-BRIDGE-MIB, sinon BRIDGE-MIB). Seules les
// adresses apprises comptent ; liste envoyée pour les ports qui en ont peu
// (appareils branchés), nombre seulement pour les autres (liens entre
// switchs).
func (r *releveTopo) macs(b *metrics.Batch) {
	type entree struct{ mac, vlan string }
	parPort := map[string][]entree{} // ifIndex → MAC
	ajouter := func(portPont, macTexte, vlan string) {
		if macTexte == "" {
			return
		}
		ifIndex, ok := r.pont()[portPont]
		if !ok {
			ifIndex = portPont // pas de table des ports du pont : souvent égal
		}
		parPort[ifIndex] = append(parPort[ifIndex], entree{macTexte, vlan})
	}
	appris := func(statuts map[string]gosnmp.SnmpPDU, idx string) bool {
		p, ok := statuts[idx]
		return !ok || entier(p.Value) == 3 // learned(3) ; pas de colonne d'état : gardé
	}
	if q := r.colonne(oidDot1qFdbPort); len(q) > 0 {
		statuts := r.colonne(oidDot1qFdbStatus)
		for idx, p := range q {
			ch := strings.Split(idx, ".")
			if len(ch) != 7 || entier(p.Value) == 0 || !appris(statuts, idx) {
				continue
			}
			ajouter(strconv.Itoa(entier(p.Value)), macIndex(ch[1:]), ch[0])
		}
	} else {
		d := r.colonne(oidDot1dFdbPort)
		statuts := r.colonne(oidDot1dFdbStatus)
		for idx, p := range d {
			ch := strings.Split(idx, ".")
			if len(ch) != 6 || entier(p.Value) == 0 || !appris(statuts, idx) {
				continue
			}
			ajouter(strconv.Itoa(entier(p.Value)), macIndex(ch), "")
		}
	}
	idx := make([]string, 0, len(parPort))
	for i := range parPort {
		idx = append(idx, i)
	}
	sort.Strings(idx)
	for _, i := range idx {
		es := parPort[i]
		// Même MAC dans plusieurs VLAN : comptée une fois.
		vus := map[string]bool{}
		uniques := es[:0]
		for _, e := range es {
			if !vus[e.mac] {
				vus[e.mac] = true
				uniques = append(uniques, e)
			}
		}
		b.Add("mirador_topo_port_macs", float64(len(uniques)), metrics.L("ifIndex", i), metrics.L("ifName", r.noms[i]))
		if len(uniques) > maxMACsPort {
			continue
		}
		sort.Slice(uniques, func(a, c int) bool { return uniques[a].mac < uniques[c].mac })
		for _, e := range uniques {
			b.Add("mirador_topo_mac_info", 1, metrics.L("ifIndex", i), metrics.L("ifName", r.noms[i]),
				metrics.L("mac", e.mac), metrics.L("vlan", e.vlan))
		}
	}
}

// vlans : VLAN des ports (Q-BRIDGE-MIB, SPEC § 254.7) : le VLAN non tagué
// (PVID) de chaque port, et le nombre de VLAN tagués (un port qui en a
// est un trunk). Rien n'est envoyé si l'équipement n'a pas ces tables.
// Coût : une ligne par port et deux par VLAN déclaré.
func (r *releveTopo) vlans(b *metrics.Batch) {
	pvid := r.colonne(oidDot1qPvid)
	if len(pvid) == 0 {
		return
	}
	membres := r.colonne(oidDot1qStaticEgress)
	nonTagues := r.colonne(oidDot1qStaticNonTags)
	tagues := map[string]int{} // port du pont → VLAN tagués
	for vlan, p := range membres {
		m, nt := octets(p.Value), octets(nonTagues[vlan].Value)
		for i, o := range m {
			for bit := 0; bit < 8; bit++ {
				masque := byte(0x80) >> bit
				if o&masque == 0 || (i < len(nt) && nt[i]&masque != 0) {
					continue // pas membre, ou membre sans étiquette
				}
				tagues[strconv.Itoa(i*8+bit+1)]++
			}
		}
	}
	ifIndex := func(portPont string) string {
		if i, ok := r.pont()[portPont]; ok {
			return i
		}
		return portPont // pas de table des ports du pont : souvent égal
	}
	ports := make([]string, 0, len(pvid))
	for p := range pvid {
		ports = append(ports, p)
	}
	sort.Slice(ports, func(a, c int) bool { return numero(ports[a]) < numero(ports[c]) })
	for _, p := range ports {
		i := ifIndex(p)
		if v := entier(pvid[p].Value); v > 0 && v < 4095 {
			b.Add("mirador_topo_port_vlan", 1, metrics.L("ifIndex", i), metrics.L("ifName", r.noms[i]), metrics.L("vlan", strconv.Itoa(v)))
		}
		if n := tagues[p]; n > 0 {
			b.Add("mirador_topo_port_tagues", float64(n), metrics.L("ifIndex", i), metrics.L("ifName", r.noms[i]))
		}
	}
}

// numero : index numérique (tri des ports), 0 sinon.
func numero(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// --- Petites conversions ----------------------------------------------------------

func trierVoisins(v []voisin) {
	sort.Slice(v, func(i, j int) bool {
		if v[i].ifIndex != v[j].ifIndex {
			return v[i].ifIndex < v[j].ifIndex
		}
		return v[i].chassis < v[j].chassis
	})
}

// entier : valeur SNMP numérique (0 si absente ou d'un autre type).
func entier(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case uint:
		return int(x) // #nosec G115 -- index et états SNMP, petits
	case uint32:
		return int(x)
	case uint64:
		return int(x) // #nosec G115 -- idem
	case int64:
		return int(x)
	}
	return 0
}

// octets : valeur SNMP en octets bruts (OctetString).
func octets(v any) []byte {
	switch x := v.(type) {
	case []byte:
		return x
	case string:
		return []byte(x)
	}
	return nil
}

// mac : « aa:bb:cc:dd:ee:ff » pour 6 octets, sinon "".
func mac(b []byte) string {
	if len(b) != 6 || (b[0]|b[1]|b[2]|b[3]|b[4]|b[5]) == 0 {
		return ""
	}
	return fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", b[0], b[1], b[2], b[3], b[4], b[5])
}

// macIndex : adresse MAC écrite dans un index (« 0.17.34.51.68.85 »).
func macIndex(ch []string) string {
	if len(ch) != 6 {
		return ""
	}
	b := make([]byte, 6)
	for i, c := range ch {
		n, err := strconv.Atoi(c)
		if err != nil || n < 0 || n > 255 {
			return ""
		}
		b[i] = byte(n)
	}
	return mac(b)
}

// identifiant : identifiant de châssis LLDP lisible selon son sous-type
// (4 : adresse MAC ; 5 : adresse réseau ; autres : texte).
func identifiant(sousType int, b []byte) string {
	switch {
	case sousType == 4 && len(b) == 6:
		return mac(b)
	case sousType == 5 && len(b) == 5 && b[0] == 1: // famille IANA 1 : IPv4
		return netip.AddrFrom4([4]byte(b[1:])).String()
	}
	return texte(b)
}

// identifiantPort : identifiant de port LLDP (3 : adresse MAC ; 4 :
// adresse réseau ; autres : texte, souvent le nom du port).
func identifiantPort(sousType int, b []byte) string {
	switch {
	case sousType == 3 && len(b) == 6:
		return mac(b)
	case sousType == 4 && len(b) == 5 && b[0] == 1:
		return netip.AddrFrom4([4]byte(b[1:])).String()
	}
	return texte(b)
}

// capsLLDP : capacités activées (BITS : octet 0, bit de poids fort = 0).
func capsLLDP(b []byte) int {
	if len(b) == 0 {
		return 0
	}
	c := 0
	bits := b[0]
	if bits&0x20 != 0 || bits&0x40 != 0 { // bridge, repeater
		c |= CapSwitch
	}
	if bits&0x08 != 0 {
		c |= CapRouteur
	}
	if bits&0x10 != 0 {
		c |= CapWiFi
	}
	if bits&0x04 != 0 {
		c |= CapTelephone
	}
	if bits&0x01 != 0 {
		c |= CapPoste
	}
	return c
}

// capsCDP : capacités CDP (entier de 32 bits en octets, poids fort d'abord).
func capsCDP(b []byte) int {
	if len(b) != 4 {
		return 0
	}
	v := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	c := 0
	if v&0x01 != 0 {
		c |= CapRouteur
	}
	if v&(0x02|0x04|0x08|0x40) != 0 { // ponts, switch, répéteur
		c |= CapSwitch
	}
	if v&0x80 != 0 {
		c |= CapTelephone
	}
	if v&0x10 != 0 {
		c |= CapPoste
	}
	return c
}
