// SPDX-License-Identifier: GPL-3.0-or-later

package leazone

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
)

// Noms des séries (contrat du SPEC § 163).
const (
	serieEtendue = "mirador_dhcp_etendue_info"
	serieBail    = "mirador_dhcp_bail_info"
	serieVLAN    = "mirador_dhcp_vlan_info"  // VLAN du serveur (SPEC § 166)
	serieServeur = "mirador_leazone_serveur" // rang du serveur lu (SPEC § 164)
	// Place dans les plages, par réseau (SPEC § 409).
	seriePlage = "mirador_dhcp_etendue_adresses" // adresses à distribuer
	seriePrise = "mirador_dhcp_etendue_prises"   // déjà données ou réservées
	// Adresses du serveur DHCP lui-même (SPEC § 409) : il n'est pas « inconnu ».
	serieAdresseServeur = "mirador_dhcp_serveur_leazone"
	job                 = "leazone"
)

// maxAdressesServeur : adresses du serveur DHCP envoyées, au plus.
const maxAdressesServeur = 256

// vlan : numéro de VLAN (1 à 4094) en texte, sinon vide.
func vlan(n json.Number) string {
	v, err := strconv.Atoi(string(n))
	if err != nil || v < 1 || v > 4094 {
		return ""
	}
	return strconv.Itoa(v)
}

// adresse : adresse IP relue et réécrite (forme canonique), sinon vide.
func adresse(s string) string {
	a, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil || a.Zone() != "" {
		return ""
	}
	return a.Unmap().String()
}

// mac : adresse MAC de 6 octets en minuscules (« aa:bb:cc:dd:ee:ff »),
// sinon vide (ni nulle, ni diffusion).
func mac(s string) string {
	m, err := net.ParseMAC(strings.TrimSpace(s))
	if err != nil || len(m) != 6 {
		return ""
	}
	t := m.String() // déjà en minuscules
	if t == "00:00:00:00:00:00" || t == "ff:ff:ff:ff:ff:ff" {
		return ""
	}
	return t
}

// Ajouter : séries des étendues et des baux. Valeurs d'étiquettes toutes
// relues (adresses et réseaux analysés, MAC normalisée, noms nettoyés et
// coupés à 64) ; un bail sans adresse ou sans MAC valide est ignoré, une
// adresse n'est envoyée qu'une fois.
func Ajouter(b *metrics.Batch, etendues []Etendue, baux []Bail) {
	L := metrics.L
	reseaux := make(map[string]string, len(etendues)) // id → réseau
	vus := map[string]bool{}
	for _, e := range etendues {
		p, err := netip.ParsePrefix(strings.TrimSpace(e.Reseau))
		if err != nil {
			continue
		}
		r := p.Masked().String()
		reseaux[e.ID] = r
		if vus[r] {
			continue
		}
		vus[r] = true
		b.Add(serieEtendue, 1, L("reseau", r), L("nom", metrics.Propre(e.Nom, 64)), L("vlan", vlan(e.VLAN)),
			L("debut", adresse(e.Debut)), L("fin", adresse(e.Fin)))
	}
	clear(vus)
	places := plages(etendues)
	for _, x := range baux {
		ip, m := adresse(x.IP), mac(x.MAC)
		if ip == "" || m == "" || vus[ip] {
			continue
		}
		vus[ip] = true
		places.prendre(ip)
		reserve := "false"
		if x.Reserve {
			reserve = "true"
		}
		b.Add(serieBail, 1, L("adresse", ip), L("mac", m), L("nom", metrics.Propre(x.NomHote, 64)),
			L("etendue", reseaux[x.Etendue]), L("vlan", vlan(x.VLAN)), L("reserve", reserve))
	}
	places.ajouter(b)
}

// plage : de debut à fin, dans un réseau IPv4.
type plage struct {
	reseau, nom string
	debut, fin  uint32
	prises      int
}

type listePlages []*plage

// plages : étendues IPv4 dont le début et la fin sont lisibles et dans leur
// réseau. Les adresses exclues ne sont pas données par l'API de Leazone : la
// plage est comptée entière.
func plages(etendues []Etendue) (out listePlages) {
	for _, e := range etendues {
		p, err := netip.ParsePrefix(strings.TrimSpace(e.Reseau))
		d, errD := netip.ParseAddr(adresse(e.Debut))
		f, errF := netip.ParseAddr(adresse(e.Fin))
		if err != nil || errD != nil || errF != nil || !d.Is4() || !f.Is4() || !p.Contains(d) || !p.Contains(f) || f.Less(d) {
			continue
		}
		n := &plage{reseau: p.Masked().String(), nom: metrics.Propre(e.Nom, 64), debut: ipv4(d), fin: ipv4(f)}
		// Deux étendues qui se chevauchent : la première gagne, sinon ses
		// adresses seraient comptées deux fois.
		if !slices.ContainsFunc(out, func(x *plage) bool { return x.debut <= n.fin && n.debut <= x.fin }) {
			out = append(out, n)
		}
	}
	return out
}

func ipv4(a netip.Addr) uint32 { b := a.As4(); return binary.BigEndian.Uint32(b[:]) }

// prendre compte une adresse donnée (ip : déjà relue, une seule fois).
func (l listePlages) prendre(ip string) {
	a, err := netip.ParseAddr(ip)
	if err != nil || !a.Is4() {
		return
	}
	n := ipv4(a)
	for _, p := range l {
		if p.debut <= n && n <= p.fin {
			p.prises++
			return
		}
	}
}

// ajouter : une paire de séries par réseau ; plusieurs plages du même
// réseau s'additionnent (le réseau n'est plein que si elles le sont toutes).
func (l listePlages) ajouter(b *metrics.Batch) {
	for i, p := range l {
		if slices.ContainsFunc(l[:i], func(x *plage) bool { return x.reseau == p.reseau }) {
			continue
		}
		total, prises := 0.0, 0
		for _, x := range l[i:] {
			if x.reseau == p.reseau {
				total += float64(x.fin-x.debut) + 1
				prises += x.prises
			}
		}
		b.Add(seriePlage, total, metrics.L("reseau", p.reseau), metrics.L("nom", p.nom))
		b.Add(seriePrise, float64(prises), metrics.L("reseau", p.reseau), metrics.L("nom", p.nom))
	}
}

// AjouterVLANs : une série par VLAN et par réseau de ses interfaces
// (mirador_dhcp_vlan_info{reseau, nom, vlan} = 1). Réseau : adresse de
// l'interface ramenée au réseau (192.168.40.251/24 → 192.168.40.0/24) ;
// écartés : lien local, boucle locale, adresse seule (/32, /128). VLAN
// hors 1 à 4094 ignoré ; nom nettoyé et coupé à 64 (vide s'il n'en a pas) ;
// un réseau n'est envoyé qu'une fois.
//
// Adresses du serveur DHCP lui-même (mirador_dhcp_serveur_leazone) : celles de
// toutes ses interfaces, VLAN ou pas, et siennes (celle que le collecteur
// interroge). Sans VLAN, Leazone passait pour un « serveur DHCP inconnu »
// (SPEC § 468).
func AjouterVLANs(b *metrics.Batch, vlans []VLAN, siennes ...netip.Addr) {
	L := metrics.L
	vus := map[netip.Prefix]bool{}
	serveurs := map[netip.Addr]bool{}
	serveur := func(ip netip.Addr) {
		if ip = ip.Unmap(); ip.Is4() && !ip.IsLoopback() && !ip.IsUnspecified() && !serveurs[ip] && len(serveurs) < maxAdressesServeur {
			serveurs[ip] = true
			b.Add(serieAdresseServeur, 1, L("serveur", ip.String()))
		}
	}
	for _, ip := range siennes {
		serveur(ip)
	}
	for _, v := range vlans {
		numero := vlan(json.Number(strconv.Itoa(v.Numero)))
		nom := metrics.Propre(v.Nom, 64)
		for _, it := range v.Interfaces {
			for i, a := range it.Adresses {
				if i >= maxReseauxVLAN {
					break
				}
				p, err := netip.ParsePrefix(strings.TrimSpace(a))
				if err != nil || p.Addr().Zone() != "" {
					continue
				}
				p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits())
				serveur(p.Addr())
				if numero == "" {
					continue // pas de VLAN : rien à nommer
				}
				p = p.Masked()
				ip := p.Addr()
				if ip.IsLinkLocalUnicast() || ip.IsLoopback() || ip.IsMulticast() || p.Bits() == ip.BitLen() || vus[p] {
					continue
				}
				if len(vus) >= maxSeriesVLAN {
					return // SPEC § 181 (revue du 10/12) : séries bornées
				}
				vus[p] = true
				b.Add(serieVLAN, 1, L("reseau", p.String()), L("nom", nom), L("vlan", numero))
			}
		}
	}
}

// adresseIP : adresse du Leazone réglée sur le collecteur, si c'est une IP.
func (c *Client) adresseIP() netip.Addr {
	u, err := url.Parse(c.cfg.Adresse)
	if err != nil {
		return netip.Addr{}
	}
	ip, _ := netip.ParseAddr(u.Hostname())
	return ip
}

// Releve : une lecture complète ajoutée au lot (rien n'est ajouté si une
// des lectures échoue ; /vlans absent d'un Leazone ancien : ignoré).
func (c *Client) Releve(ctx context.Context, b *metrics.Batch) error {
	if strings.HasPrefix(c.cfg.Jeton, config.PrefixeSecretChiffre) {
		return errSecret
	}
	ctxR, fin := context.WithTimeout(ctx, 50*time.Second)
	defer fin()
	etendues, baux, err := c.Lire(ctxR)
	if err != nil {
		return err
	}
	vlans, err := c.LireVLANs(ctxR)
	if err != nil {
		return err
	}
	Ajouter(b, etendues, baux)
	AjouterVLANs(b, vlans, c.adresseIP())
	return nil
}

// Releve : un relevé avec un client neuf (essais, interface).
func Releve(ctx context.Context, cfg config.Leazone, b *metrics.Batch) error {
	c := Nouveau(cfg)
	defer c.Fermer()
	return c.Releve(ctx, b)
}

// releveCluster : relevé sur le premier serveur qui répond, dans l'ordre
// (principal, puis secours). Rend le rang du serveur lu (0 = principal) et
// l'erreur du principal (nil s'il a répondu). Tous en échec : erreur du
// principal (sa cause est la plus utile à afficher). Rien n'est ajouté au
// lot par un serveur en échec (Releve n'ajoute qu'une lecture complète).
func releveCluster(ctx context.Context, clients []*Client, b *metrics.Batch) (int, error, error) {
	var errPrincipal error
	for i, c := range clients {
		err := c.Releve(ctx, b)
		if err == nil {
			return i, errPrincipal, nil
		}
		if i == 0 {
			errPrincipal = err
		}
		if ctx.Err() != nil {
			break // arrêt : pas d'essai sur les secours
		}
	}
	return -1, errPrincipal, errPrincipal
}

// Tourner : relevé à son rythme (un lot par relevé, instance = équipement
// rattaché, job="leazone"), jusqu'à l'arrêt. « up » vaut 0 si aucun
// serveur ne répond, avec mirador_releve_erreur{motif} (valeur : heure de
// l'échec, en secondes, pour que le serveur garde le plus récent).
// Cluster (SPEC § 164) : le principal est essayé en premier à chaque
// relevé, puis les secours dans l'ordre. mirador_leazone_serveur dit quel
// serveur a répondu (0 = principal, 1 = premier secours…) ; lu sur un
// secours, mirador_releve_erreur{motif} donne la cause de l'échec du
// principal. Une erreur n'est écrite au journal qu'à son premier passage.
func Tourner(ctx context.Context, cfg config.Leazone, envoyer func(*metrics.Batch), journal *slog.Logger) {
	intervalle := time.Duration(cfg.Intervalle)
	if intervalle == 0 {
		intervalle = config.IntervalleLeazoneDefaut
	}
	t := time.NewTicker(intervalle)
	defer t.Stop()
	serveurs := cfg.Serveurs()
	clients := make([]*Client, len(serveurs))
	for i, s := range serveurs {
		clients[i] = Nouveau(s)
		defer clients[i].Fermer()
	}
	dernier := ""
	for {
		b := metrics.NewBatch(256, []metrics.Label{metrics.L("instance", cfg.Machine), metrics.L("job", job)})
		b.Reset(time.Now().UnixMilli())
		rang, errPrincipal, err := releveCluster(ctx, clients, b)
		if err != nil && ctx.Err() != nil {
			return // relevé coupé par l'arrêt : pas de faux « up=0 »
		}
		up := 1.0
		texte := ""
		switch {
		case err != nil:
			up = 0
			b.Add("mirador_releve_erreur", float64(time.Now().Unix()), metrics.L("motif", Motif(err)))
			texte = err.Error()
		case rang > 0:
			// Lu sur un secours : la cause de l'échec du principal est
			// envoyée comme un échec (même série), up reste à 1.
			b.Add("mirador_releve_erreur", float64(time.Now().Unix()), metrics.L("motif", Motif(errPrincipal)))
			texte = "secours " + serveurs[rang].Adresse + " : " + errPrincipal.Error()
		}
		if err == nil {
			b.Add(serieServeur, float64(rang))
		}
		if texte != "" && texte != dernier && journal != nil {
			if err != nil {
				journal.Warn("Leazone : relevé en échec", "serveur", cfg.Adresse, "secours", len(cfg.Secours), "erreur", err)
			} else {
				journal.Warn("Leazone : principal en échec, lu sur un secours", "serveur", cfg.Adresse,
					"secours", serveurs[rang].Adresse, "erreur", errPrincipal)
			}
		}
		dernier = texte
		b.Add("up", up)
		envoyer(b)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
