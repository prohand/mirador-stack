// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package collect

import (
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"mirador-stack/internal/agent/metrics"
)

// Voisins : appareils vus par la machine sur ses réseaux (IPAM étape 2,
// SPEC § 163), lus dans la table des voisins du noyau, SANS envoyer de
// trafic :
//
//		mirador_voisin_info{adresse, mac, interface} = 1
//
//	  - IPv4 : /proc/net/arp (lisible par tous) ;
//	  - IPv4 et IPv6 : netlink (RTM_GETNEIGH, la même table que « ip neigh »).
//	    Si netlink est refusé (service systemd durci, conteneur, droits), on
//	    garde /proc/net/arp seul, sans erreur ni ligne au journal ;
//	  - gardés : états joignable, périmé, en attente, en vérification,
//	    permanent (REACHABLE, STALE, DELAY, PROBE, PERMANENT) ; MAC valide (6
//	    octets, ni nulle ni diffusion), écrite « aa:bb:cc:dd:ee:ff » ; ni boucle
//	    locale, ni multidiffusion, ni adresse non spécifiée, ni lien local
//	    IPv6 ;
//	  - sans doublon (adresse, MAC, interface), 4 096 voisins au plus ;
//	  - relu toutes les 5 min, comme les adresses (Ecoutes), envoyé à chaque
//	    passage lent pour que les séries ne disparaissent pas.
//
// Créé seulement si la configuration a « ipam_voisins » vrai (posé par le
// serveur) : sinon rien n'est lu ni envoyé.
type Voisins struct {
	proc       string
	maintenant func() time.Time
	// netlink : lecture par netlink (remplaçable en test).
	netlink func(t *tableVoisins) error

	lu    time.Time
	liste []voisin
}

// voisin : une ligne de la table des voisins.
type voisin struct {
	adresse, mac, iface string
}

// maxVoisins : voisins gardés par machine (SPEC § 163).
const maxVoisins = 4096

// NewVoisins crée le collecteur (proc : racine de /proc).
func NewVoisins(proc string) *Voisins {
	return &Voisins{proc: proc, maintenant: time.Now, netlink: lireVoisinsNetlink}
}

func (v *Voisins) Nom() string { return "voisins" }
func (v *Voisins) Lent() bool  { return true }

func (v *Voisins) Collecter(b *metrics.Batch) error {
	t := v.maintenant()
	var err error
	if v.lu.IsZero() || t.Sub(v.lu) >= relectureEcoutes {
		v.lu = t
		v.liste, err = v.lire()
	}
	for _, x := range v.liste {
		b.Add("mirador_voisin_info", 1, metrics.L("adresse", x.adresse), metrics.L("mac", x.mac), metrics.L("interface", x.iface))
	}
	return err
}

// lire : netlink d'abord (états connus, IPv6 compris), puis /proc/net/arp
// (doublons retirés). Erreur seulement si rien n'a pu être lu du tout.
func (v *Voisins) lire() ([]voisin, error) {
	t := nouvelleTable()
	errNetlink := v.netlink(t) // échec : on garde ce qui a été lu, sans bruit
	errArp := lireArp(filepath.Join(v.proc, "net", "arp"), t)
	if errArp != nil && errNetlink != nil {
		return t.liste, errArp
	}
	return t.liste, nil
}

// --- Table (filtres, doublons, limite) ---------------------------------------

type cleVoisin struct {
	adresse netip.Addr
	mac     [6]byte
	iface   string
}

// tableVoisins : voisins gardés, sans doublon, 4 096 au plus.
type tableVoisins struct {
	vu    map[cleVoisin]struct{}
	liste []voisin
}

func nouvelleTable() *tableVoisins {
	return &tableVoisins{vu: map[cleVoisin]struct{}{}}
}

// pleine : la limite est atteinte (la lecture peut s'arrêter).
func (t *tableVoisins) pleine() bool { return len(t.liste) >= maxVoisins }

// ajouter garde le voisin s'il passe les filtres (l'état a déjà été
// vérifié par l'appelant).
func (t *tableVoisins) ajouter(ip netip.Addr, mac []byte, iface string) {
	if t.pleine() || iface == "" || !adresseVoisinGardee(ip) || !macVoisinValide(mac) {
		return
	}
	ip = ip.Unmap()
	cle := cleVoisin{adresse: ip, mac: [6]byte(mac), iface: iface}
	if _, ok := t.vu[cle]; ok {
		return
	}
	t.vu[cle] = struct{}{}
	t.liste = append(t.liste, voisin{adresse: ip.String(), mac: net.HardwareAddr(mac).String(), iface: iface})
}

// adresseVoisinGardee : ni boucle locale, ni multidiffusion, ni non
// spécifiée, ni lien local IPv6 (fe80::/10). Le lien local IPv4
// (169.254.0.0/16) est gardé : le contrat ne le retire pas.
func adresseVoisinGardee(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsLoopback() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	return !(ip.Is6() && ip.IsLinkLocalUnicast())
}

// macVoisinValide : 6 octets, ni 00:00:00:00:00:00 ni ff:ff:ff:ff:ff:ff.
func macVoisinValide(mac []byte) bool {
	if len(mac) != 6 {
		return false
	}
	nulle, diffusion := true, true
	for _, o := range mac {
		nulle = nulle && o == 0
		diffusion = diffusion && o == 0xff
	}
	return !nulle && !diffusion
}

// --- /proc/net/arp ----------------------------------------------------------

// atfCom : drapeau « complet » de /proc/net/arp. Le noyau le pose pour les
// états valides (REACHABLE, STALE, DELAY, PROBE, PERMANENT, et NOARP dont
// la MAC est nulle, donc retirée par le filtre MAC) ; les entrées
// incomplètes ou en échec ont 0x0.
const atfCom = 0x2

// lireArp lit /proc/net/arp :
//
//	IP address       HW type     Flags       HW address            Mask     Device
//	192.168.1.1      0x1         0x2         aa:bb:cc:dd:ee:ff     *        eth0
func lireArp(chemin string, t *tableVoisins) error {
	premiere := true
	return parLigne(chemin, func(l []byte) {
		if premiere { // en-tête
			premiere = false
			return
		}
		if t.pleine() {
			return
		}
		ip, mac, iface, ok := ligneArp(string(l))
		if ok {
			t.ajouter(ip, mac, iface)
		}
	})
}

// ligneArp : adresse, MAC et interface d'une ligne complète de /proc/net/arp.
func ligneArp(l string) (netip.Addr, net.HardwareAddr, string, bool) {
	ch := strings.Fields(l)
	if len(ch) < 6 {
		return netip.Addr{}, nil, "", false
	}
	drapeaux, err := strconv.ParseUint(strings.TrimPrefix(ch[2], "0x"), 16, 32)
	if err != nil || drapeaux&atfCom == 0 {
		return netip.Addr{}, nil, "", false
	}
	ip, err := netip.ParseAddr(ch[0])
	if err != nil || !ip.Is4() {
		return netip.Addr{}, nil, "", false
	}
	mac, err := net.ParseMAC(ch[3])
	if err != nil {
		return netip.Addr{}, nil, "", false
	}
	return ip, mac, ch[5], true
}

// --- netlink (RTM_GETNEIGH) -------------------------------------------------

// etatsGardes : REACHABLE, STALE, DELAY, PROBE, PERMANENT (pas INCOMPLETE,
// FAILED, NOARP, NONE).
const etatsGardes = unix.NUD_REACHABLE | unix.NUD_STALE | unix.NUD_DELAY | unix.NUD_PROBE | unix.NUD_PERMANENT

// Bornes de la lecture netlink.
const (
	attenteNetlink     = 2 * time.Second // une réponse du noyau, au plus
	tailleTamponNL     = 64 << 10        // un message de la réponse tient dedans
	maxLecturesNetlink = 1024            // ~64 Mio au pire : la table du noyau est bornée bien avant
	seqVoisins         = 1               // numéro de la demande (une socket par lecture)
)

// lireVoisinsNetlink demande au noyau sa table des voisins (IPv4 et IPv6)
// par une socket netlink locale (aucun paquet ne sort de la machine).
func lireVoisinsNetlink(t *tableVoisins) error {
	noms, err := nomsInterfaces()
	if err != nil {
		return err
	}
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC, unix.NETLINK_ROUTE)
	if err != nil {
		return err // refusé par systemd (RestrictAddressFamilies) ou le conteneur
	}
	defer unix.Close(fd) //nolint:errcheck // socket locale, rien à écrire
	tv := unix.NsecToTimeval(attenteNetlink.Nanoseconds())
	if err := unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &tv); err != nil {
		return err
	}
	if err := unix.Bind(fd, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return err
	}
	if err := unix.Sendto(fd, demandeVoisins(seqVoisins), 0, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return err
	}
	buf := make([]byte, tailleTamponNL)
	for range maxLecturesNetlink {
		n, de, err := unix.Recvfrom(fd, buf, 0)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return err
		}
		// Seul le noyau (port 0) répond ; le reste est ignoré.
		if sa, ok := de.(*unix.SockaddrNetlink); !ok || sa.Pid != 0 {
			continue
		}
		fini, err := analyserNetlink(buf[:n], seqVoisins, noms, t)
		if err != nil || fini {
			return err
		}
	}
	return errors.New("netlink : réponse trop longue")
}

// nomsInterfaces : index → nom des interfaces (net.Interfaces passe lui
// aussi par netlink : s'il échoue, netlink est indisponible).
func nomsInterfaces() (map[int32]string, error) {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	noms := make(map[int32]string, len(ifs))
	for _, i := range ifs {
		if i.Index > 0 && i.Index <= 1<<30 {
			noms[int32(i.Index)] = i.Name // #nosec G115 -- borné juste au-dessus
		}
	}
	return noms, nil
}

// demandeVoisins : nlmsghdr + ndmsg (famille AF_UNSPEC : IPv4 et IPv6),
// demande de toute la table (NLM_F_DUMP). Ordre des octets de la machine.
func demandeVoisins(seq uint32) []byte {
	const taille = unix.SizeofNlMsghdr + unix.SizeofNdMsg // 28 octets
	b := make([]byte, taille)
	ne := binary.NativeEndian
	ne.PutUint32(b[0:4], taille)
	ne.PutUint16(b[4:6], unix.RTM_GETNEIGH)
	ne.PutUint16(b[6:8], unix.NLM_F_REQUEST|unix.NLM_F_DUMP)
	ne.PutUint32(b[8:12], seq)
	// pid (12:16) = 0, ndmsg tout à zéro.
	return b
}

// alignerNL : longueurs netlink arrondies à 4 octets.
func alignerNL(n int) int { return (n + 3) &^ 3 }

// analyserNetlink lit une réponse (plusieurs messages à la suite) et garde
// les voisins RTM_NEWNEIGH. fini : fin de la réponse (NLMSG_DONE) ou table
// pleine. Les messages d'une autre demande (seq) sont sautés ; un message
// mal formé arrête l'analyse de ce tampon.
func analyserNetlink(donnees []byte, seq uint32, noms map[int32]string, t *tableVoisins) (bool, error) {
	ne := binary.NativeEndian
	for len(donnees) >= unix.SizeofNlMsghdr {
		longueur := int(ne.Uint32(donnees[0:4]))
		if longueur < unix.SizeofNlMsghdr || longueur > len(donnees) {
			return false, errors.New("netlink : message tronqué")
		}
		typ, s := ne.Uint16(donnees[4:6]), ne.Uint32(donnees[8:12])
		corps := donnees[unix.SizeofNlMsghdr:longueur]
		suivant := min(alignerNL(longueur), len(donnees))
		donnees = donnees[suivant:]
		if s != seq {
			continue
		}
		switch typ {
		case unix.NLMSG_DONE:
			return true, nil
		case unix.NLMSG_ERROR:
			// Code d'erreur négatif (-EPERM…) ; 0 = simple accusé de réception.
			if len(corps) < 4 {
				return true, errors.New("netlink : erreur du noyau")
			}
			if code := int32(ne.Uint32(corps[0:4])); code < 0 { // #nosec G115 -- code d'erreur signé du noyau
				return true, unix.Errno(-code)
			}
			return true, nil
		case unix.RTM_NEWNEIGH:
			voisinNetlink(corps, noms, t)
			if t.pleine() {
				return true, nil
			}
		}
	}
	return false, nil
}

// voisinNetlink : un message RTM_NEWNEIGH = ndmsg (famille, index de
// l'interface, état…) suivi d'attributs (NDA_DST : adresse, NDA_LLADDR : MAC).
//
//	ndmsg : famille (1) remplissage (3) index (4) état (2) drapeaux (1) type (1)
func voisinNetlink(corps []byte, noms map[int32]string, t *tableVoisins) {
	if len(corps) < unix.SizeofNdMsg {
		return
	}
	ne := binary.NativeEndian
	famille := corps[0]
	index := int32(ne.Uint32(corps[4:8])) // #nosec G115 -- index signé (int dans le noyau)
	etat := ne.Uint16(corps[8:10])
	if (famille != unix.AF_INET && famille != unix.AF_INET6) || etat&etatsGardes == 0 {
		return
	}
	var ip netip.Addr
	var mac []byte
	attrs := corps[unix.SizeofNdMsg:]
	for len(attrs) >= unix.SizeofRtAttr {
		l := int(ne.Uint16(attrs[0:2]))
		if l < unix.SizeofRtAttr || l > len(attrs) {
			return // attribut mal formé : message ignoré
		}
		valeur := attrs[unix.SizeofRtAttr:l]
		switch ne.Uint16(attrs[2:4]) {
		case unix.NDA_DST:
			ip, _ = netip.AddrFromSlice(valeur)
		case unix.NDA_LLADDR:
			mac = valeur
		}
		attrs = attrs[min(alignerNL(l), len(attrs)):]
	}
	if (famille == unix.AF_INET && !ip.Is4()) || (famille == unix.AF_INET6 && !ip.Is6()) {
		return
	}
	t.ajouter(ip, mac, noms[index])
}
