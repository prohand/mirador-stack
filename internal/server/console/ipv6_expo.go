// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/netip"
	"slices"
	"strconv"
	"time"

	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/ipam"
)

// Bloc « IPv6 globale » de la page d'une machine (demande du 16/12, SPEC
// § 229). Une machine du LAN (IPv4 privée) a souvent aussi une IPv6
// globale (2a01:…) : pas de NAT en IPv6, elle est joignable depuis
// Internet si la box et son propre pare-feu laissent passer. Piège
// classique : iptables bloque en IPv4, ip6tables laisse tout passer.
//
// Données déjà là, rien de plus n'est relevé : adresses des interfaces
// (mirador_adresse_info), ports en écoute (mirador_port_ecoute), politique
// IPv6 lue par l'assistant root (node_firewall6_input_rules, 0.6.x et plus)
// et type de sous-réseau choisi dans l'IPAM (ipam_genres). Coût : trois
// requêtes instantanées par affichage de la page, une petite lecture SQL.

type vueIPv6 struct {
	Adresses []string // IPv6 globales des interfaces du LAN
	Ports    []string // ports ouverts sur toutes les adresses ou sur l'une d'elles
	// Pare-feu IPv6 : Connu faux = assistant ancien ou désactivé.
	Connu             bool
	Outil, Politique  string
	Etat, Classe      string // « protégée » ok, « à vérifier » attention, « joignable ? » erreur
	Ouverte, Inconnue bool
	Essai             string // commande à lancer depuis l'extérieur (nc -6)
}

// adresseIface : une adresse d'une interface.
type adresseIface struct {
	iface string
	ip    netip.Addr
}

// globalesLAN : IPv6 globales des interfaces qui ont aussi une IPv4 privée
// (même devinette que l'IPAM, ipam.deviner) ; un type choisi à la main
// dans l'IPAM l'emporte (LAN : gardée même sans IPv4 privée ; DMZ ou
// Internet : écartée, l'exposition y est voulue ou déjà connue).
func globalesLAN(as []adresseIface, choix map[netip.Prefix]string) []string {
	privee := map[string]bool{}
	for _, a := range as {
		if a.ip.Is4() && ipam.Privee(a.ip) {
			privee[a.iface] = true
		}
	}
	var out []string
	for _, a := range as {
		if !a.ip.Is6() || a.ip.Is4In6() || ipam.Privee(a.ip) || !a.ip.IsGlobalUnicast() {
			continue
		}
		lan := privee[a.iface]
		bits := -1
		for p, g := range choix {
			if p.Contains(a.ip) && p.Bits() > bits {
				bits, lan = p.Bits(), g == ipam.GenreLAN
			}
		}
		if lan && !slices.Contains(out, a.ip.String()) {
			out = append(out, a.ip.String())
		}
	}
	slices.Sort(out)
	return out
}

// etatIPv6 : état du bloc d'après les ports et la politique IPv6.
func etatIPv6(v *vueIPv6) {
	switch {
	case v.Connu && (v.Politique == "DROP" || v.Politique == "REJECT"):
		v.Etat, v.Classe = "protégée", "ok"
	case v.Connu && len(v.Ports) > 0:
		v.Etat, v.Classe, v.Ouverte = "joignable depuis Internet ?", "erreur", true
	case v.Connu:
		v.Etat, v.Classe = "aucun port ouvert", "attention"
	default:
		v.Etat, v.Classe, v.Inconnue = "pare-feu IPv6 inconnu", "attention", true
	}
}

// ipv6De : le bloc d'une machine à agent ; nil s'il n'y a rien à dire (pas
// d'IPv6 globale de LAN).
func (c *Console) ipv6De(ctx context.Context, m flotte.InfoMachine, relevePar string, t time.Time) *vueIPv6 {
	if m.Type != "agent" || relevePar != "" {
		return nil
	}
	inst := `instance=` + strconv.Quote(m.Nom)
	e, err := c.instant(ctx, `max by (interface, adresse) (last_over_time(mirador_adresse_info{`+inst+`}[15m]))`, t)
	if err != nil {
		return nil
	}
	var as []adresseIface
	for _, x := range e {
		if ip, err := netip.ParseAddr(x.Etiquettes.Get("adresse")); err == nil {
			// Zone IPv6 (« %… ») retirée : ParseAddr y accepte tout
			// caractère, et l'adresse finit dans une commande à copier.
			as = append(as, adresseIface{x.Etiquettes.Get("interface"), ip.WithZone("").Unmap()})
		}
	}
	v := &vueIPv6{Adresses: globalesLAN(as, c.genresChoisis(ctx))}
	if len(v.Adresses) == 0 {
		return nil
	}
	if e, err := c.instant(ctx, `max by (port, adresse, ipv6) (last_over_time(mirador_port_ecoute{`+inst+`}[15m]))`, t); err == nil {
		var ports []int
		for _, x := range e {
			p, err := strconv.Atoi(x.Etiquettes.Get("port"))
			if err == nil && joignableIPv6(x.Etiquettes.Get("adresse"), x.Etiquettes.Get("ipv6"), v.Adresses) && !slices.Contains(ports, p) {
				ports = append(ports, p)
			}
		}
		slices.Sort(ports)
		for _, p := range ports {
			v.Ports = append(v.Ports, strconv.Itoa(p))
		}
	}
	if e, err := c.instant(ctx, `last_over_time(node_firewall6_input_rules{`+inst+`}[1h])`, t); err == nil && len(e) > 0 {
		v.Connu, v.Outil, v.Politique = true, e[0].Etiquettes.Get("tool"), e[0].Etiquettes.Get("policy")
	}
	etatIPv6(v)
	port := "22"
	if len(v.Ports) > 0 {
		port = v.Ports[0]
	}
	v.Essai = "nc -6 -zv -w 3 " + v.Adresses[0] + " " + port
	return v
}

// joignableIPv6 : une écoute (étiquettes adresse et ipv6 de
// mirador_port_ecoute) répond-elle sur une IPv6 globale de la machine ?
//
// Revue du 16/12, SPEC § 230 : seulement « * », « :: », « [::] » ou une
// des IPv6 globales. Pas « 0.0.0.0 » (IPv4 seulement), ni « * » marqué
// ipv6="non" par l'agent (vu seulement en 0.0.0.0 ; un agent plus ancien
// n'envoie pas l'étiquette : « * » reste compté, comme avant).
func joignableIPv6(adresse, ipv6 string, globales []string) bool {
	switch adresse {
	case "*":
		return ipv6 != "non"
	case "::", "[::]":
		return true
	}
	return slices.Contains(globales, adresse)
}

// genresChoisis : types de sous-réseau choisis à la main dans l'IPAM.
func (c *Console) genresChoisis(ctx context.Context) map[netip.Prefix]string {
	out := map[netip.Prefix]string{}
	// Seulement les sous-réseaux encore connus de l'IPAM (revue du 16/12).
	rows, err := c.db.QueryContext(ctx, `SELECT g.prefixe, g.genre FROM ipam_genres g JOIN ipam_reseaux r ON r.prefixe = g.prefixe`)
	if err != nil {
		return out
	}
	defer rows.Close() //nolint:errcheck // lecture seule
	for rows.Next() {
		var p, g string
		if rows.Scan(&p, &g) == nil {
			if pr, err := netip.ParsePrefix(p); err == nil {
				out[pr] = g
			}
		}
	}
	return out
}
