// SPDX-License-Identifier: GPL-3.0-or-later

package checks

// Adresses refusées aux checks http, tcp et ping.
//
// Les checks viennent du serveur (modèles de surveillance) : un serveur
// compromis ne doit pas s'en servir pour lire, depuis la machine, ce qu'elle
// seule peut joindre et qui n'est pas un service à surveiller :
//   - le lien local (169.254.0.0/16, fe80::/10 : métadonnées des clouds,
//     qui donnent les secrets de la machine), revue du 28/11, M4 ;
//   - les autres adresses de métadonnées connues, hors lien local
//     (SPEC § 181 (revue du 10/12)) ;
//   - le relais Docker de l'agent (SPEC § 181 (revue du 10/12)) : le check
//     tourne sous le compte mirador-agent, que la règle iptables du relais
//     laisse passer ; avec « contient », un serveur compromis lisait l'API
//     Docker (variables d'environnement des conteneurs) un caractère après
//     l'autre.
//
// Le contrôle porte sur l'adresse réellement jointe (après résolution DNS,
// à chaque redirection). Le LAN et la machine elle-même restent permis :
// c'est le but des checks.
//
// Coût : quelques comparaisons par connexion ; la lecture des adresses du
// pont du relais (une requête netlink, ~50 µs) n'a lieu que pour une adresse
// privée, au plus 50 checks par minute.

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"syscall"

	"mirador-stack/internal/adresses"
)

// metadonneesCloud : services de métadonnées hors du lien local.
var metadonneesCloud = []netip.Prefix{
	netip.MustParsePrefix("fd00:ec2::254/128"),  // AWS (IMDS en IPv6)
	netip.MustParsePrefix("100.100.100.200/32"), // Alibaba Cloud
	netip.MustParsePrefix("192.0.0.192/32"),     // Oracle Cloud (ancienne adresse)
	netip.MustParsePrefix("168.63.129.16/32"),   // Azure (WireServer)
}

// Relais Docker posé par l'installeur (deploy/agent/mirador-agent-install.sh) :
// réseau dédié, pont « br-mirador », plage 172.31.254.0/29 par défaut
// (changeable par --docker-reseau), relais sur la 2e adresse, port 2375.
const (
	pontRelais      = "br-mirador"
	portRelaisPlage = 2375
)

var plageRelaisDefaut = netip.MustParsePrefix("172.31.254.0/29")

// metadonnees : adresse d'un service de métadonnées hors lien local.
func metadonnees(ip net.IP) bool {
	a, ok := netip.AddrFromSlice(ip)
	if !ok {
		return true
	}
	a = adresses.Normaliser(a)
	for _, p := range metadonneesCloud {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// refus : adresses refusées en plus du lien local, selon la configuration.
type refus struct {
	// portLocal : port du relais Docker sur la machine (MIRADOR_DOCKER,
	// http://127.0.0.1:PORT) ; 0 : pas de relais en http.
	portLocal int
	// pont : plages du réseau dédié au relais (adresses du pont br-mirador ;
	// remplacée dans les tests).
	pont func() []netip.Prefix
}

// nouveauRefus : refus pour l'adresse Docker de la configuration (déjà
// validée : http://127.0.0.1:PORT, http://[::1]:PORT, http://localhost:PORT
// ou unix:///chemin).
func nouveauRefus(docker string) refus {
	r := refus{pont: plagesPont}
	if u, err := url.Parse(docker); err == nil && u.Scheme == "http" {
		r.portLocal, _ = strconv.Atoi(u.Port())
	}
	return r
}

// plagesPont : plages IP du pont du relais Docker (aucune s'il n'existe pas).
func plagesPont() []netip.Prefix {
	itf, err := net.InterfaceByName(pontRelais)
	if err != nil {
		return nil
	}
	l, err := itf.Addrs()
	if err != nil {
		return nil
	}
	var out []netip.Prefix
	for _, a := range l {
		n, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip, ok := netip.AddrFromSlice(n.IP)
		if !ok {
			continue
		}
		bits, _ := n.Mask.Size()
		if p, err := ip.Unmap().Prefix(bits); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// raison : pourquoi l'adresse ip:port est refusée ("" : permise).
func (r refus) raison(ip net.IP, port int) string {
	a, ok := netip.AddrFromSlice(ip)
	if !ok {
		return "illisible"
	}
	a = adresses.Normaliser(a)
	switch {
	case adresses.LienLocal(ip):
		return "lien local"
	case metadonnees(ip):
		return "métadonnées du cloud"
	case r.portLocal > 0 && port == r.portLocal && (a.IsLoopback() || a.IsUnspecified()):
		return "relais Docker"
	case port == portRelaisPlage && plageRelaisDefaut.Contains(a):
		return "relais Docker"
	}
	if a.IsPrivate() && r.pont != nil {
		for _, p := range r.pont() {
			if p.Contains(a) {
				return "réseau du relais Docker"
			}
		}
	}
	return ""
}

// controle : fonction net.Dialer.Control (adresse réellement jointe).
func (r refus) controle(_, adresse string, _ syscall.RawConn) error {
	hote, p, err := net.SplitHostPort(adresse)
	if err != nil {
		return err
	}
	port, _ := strconv.Atoi(p)
	ip := net.ParseIP(hote)
	if ip == nil {
		return fmt.Errorf("adresse %s refusée (illisible)", hote)
	}
	if pourquoi := r.raison(ip, port); pourquoi != "" {
		return fmt.Errorf("adresse %s refusée (%s)", net.JoinHostPort(hote, p), pourquoi)
	}
	return nil
}

// numeroteur : connexions des checks http et tcp (adresses refusées : voir
// en tête de fichier).
func numeroteur(r refus) *net.Dialer {
	return &net.Dialer{Control: r.controle}
}
