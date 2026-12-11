// SPDX-License-Identifier: GPL-3.0-or-later

// Package ipam : adresses IP du parc (demande du 08/12, maquette validée,
// SPEC § 158), pour remplacer phpIPAM. Tout est rempli tout seul à partir
// des données déjà reçues ; la seule saisie est une note par adresse ou par
// sous-réseau.
//
// Sources (étape 1) :
//   - agents : adresses de leurs interfaces, avec le préfixe et la MAC
//     (série mirador_adresse_info, étiquettes « prefixe » et « mac » envoyées
//     seulement quand l'IPAM est activé) ;
//   - appareils UniFi : IP, MAC et nom des bornes, switchs et passerelles
//     (série unpoller_device_info, déjà reçue).
//
// Sources (étape 2, SPEC § 163) :
//   - voisins : tables ARP / NDP lues par les agents et les collecteurs
//     (mirador_voisin_info), sur les machines choisies ;
//   - DHCP : baux (IP, MAC, nom) lus par les agents (dnsmasq, Pi-hole, ISC,
//     Kea) ou par Leazone, et étendues (nom, VLAN, plage) via Leazone
//     (séries mirador_dhcp_etendue_info, mirador_dhcp_bail_info) ;
//   - scan ping : adresses qui répondent au ping du collecteur
//     (mirador_ipam_ping_vu), sur les sous-réseaux cochés.
//
// Fonction désactivable (désactivée par défaut) : désactivée, rien n'est lu
// ni écrit, les agents n'envoient rien de plus, la page n'existe pas.
//
// Coût : un tour toutes les 5 minutes (deux requêtes instantanées, une
// transaction) ; aucune donnée gardée en mémoire entre deux tours.
package ipam

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
)

// Cle : réglages de l'IPAM dans la table reglages.
const Cle = "ipam"

// cleEtat : état du dernier tour (sources lues, nombres, erreur).
const cleEtat = "ipam_etat"

// Sources (bits de la colonne sources).
const (
	SourceAgent  = 1
	SourceUniFi  = 2
	SourceVoisin = 4  // table ARP / NDP d'une machine
	SourceDHCP   = 8  // bail Leazone
	SourcePing   = 16 // répond au scan ping
	toutesSource = SourceAgent | SourceUniFi | SourceVoisin | SourceDHCP | SourcePing
)

// Limites de l'étape 2.
const (
	// PingMaxAdresses : adresses IPv4 scannées au plus (tous sous-réseaux).
	PingMaxAdresses = 4096
	// ExclusMax : machines exclues de la lecture des voisins, au plus.
	ExclusMax = 5000
)

// Reglages : réglés dans Réglages › IPAM.
type Reglages struct {
	Actif bool `json:"actif"`
	// Sources lues.
	Agents  bool `json:"agents"`
	UniFi   bool `json:"unifi"`
	Voisins bool `json:"voisins"` // tables ARP / NDP (étape 2)
	Leazone bool `json:"leazone"` // étendues et baux DHCP (étape 2)
	// VoisinsExclus : machines qui ne lisent pas leurs voisins (toutes les
	// autres les lisent).
	VoisinsExclus []string `json:"voisins_exclus,omitempty"`
	// Ping : scan ping depuis les collecteurs (coupé par défaut), sur les
	// sous-réseaux IPv4 cochés, toutes les PingHeures heures.
	Ping        bool     `json:"ping"`
	PingReseaux []string `json:"ping_reseaux,omitempty"`
	PingHeures  int      `json:"ping_heures"`
	// Decouverte : les collecteurs essaient une liste fixe de ports TCP
	// courants sur les appareils de leur table ARP, une fois par jour, pour
	// proposer des sondes (SPEC § 197). Coupée par défaut ; ne dépend pas
	// de Actif.
	Decouverte bool `json:"decouverte"`
	// AlerteInconnu : notification pour un appareil inconnu présent depuis
	// 10 minutes (coupée par défaut).
	AlerteInconnu bool `json:"alerte_inconnu"`
	// LibreJours : une adresse pas vue depuis ce nombre de jours compte
	// comme libre (elle reste listée, grisée).
	LibreJours int `json:"libre_jours"`
	// PleinPct : sous-réseau « presque plein » à partir de ce taux.
	PleinPct int `json:"plein_pct"`
	// HistoriqueJours : une adresse pas vue depuis ce nombre de jours est
	// effacée (ses notes restent).
	HistoriqueJours int `json:"historique_jours"`
	// NomsPriorite : nom gardé quand UniFi et le DHCP en donnent un pour la
	// même adresse et la même MAC (SPEC § 164) : PrioriteUniFi (alias saisi
	// dans le contrôleur d'abord, défaut) ou PrioriteDHCP (nom du bail
	// d'abord). Le nom d'hôte vu par UniFi (sans alias) passe toujours
	// après le bail DHCP.
	NomsPriorite string `json:"noms_priorite"`
}

// Choix de NomsPriorite.
const (
	PrioriteUniFi = "unifi"
	PrioriteDHCP  = "dhcp"
)

// Defaut : désactivé ; sources cochées pour le jour où il est activé.
func Defaut() Reglages {
	return Reglages{Agents: true, UniFi: true, Voisins: true, Leazone: true, PingHeures: 1,
		LibreJours: 30, PleinPct: 90, HistoriqueJours: 90, NomsPriorite: PrioriteUniFi}
}

// Valider : bornes des réglages.
func (r Reglages) Valider() error {
	switch {
	case r.LibreJours < 1 || r.LibreJours > 365:
		return errors.New("adresse libre après 1 à 365 jours")
	case r.PleinPct < 50 || r.PleinPct > 100:
		return errors.New("« presque plein » entre 50 et 100 %")
	case r.HistoriqueJours < 7 || r.HistoriqueJours > 730:
		return errors.New("historique de 7 à 730 jours")
	case r.HistoriqueJours < r.LibreJours:
		return errors.New("l'historique doit être au moins aussi long que le délai « libre »")
	case r.PingHeures < 1 || r.PingHeures > 24:
		return errors.New("scan ping toutes les 1 à 24 heures")
	case len(r.VoisinsExclus) > ExclusMax:
		return errors.New("trop de machines exclues")
	case r.NomsPriorite != PrioriteUniFi && r.NomsPriorite != PrioriteDHCP:
		return errors.New("priorité des noms : « unifi » ou « dhcp »")
	}
	if _, err := PrefixesPing(r.PingReseaux); err != nil {
		return err
	}
	return nil
}

// PingBitsMin : plus grand sous-réseau scanné, /20 (4 096 adresses, la
// limite totale ; le collecteur refuse aussi au-delà).
const PingBitsMin = 20

// PrefixesPing : sous-réseaux du scan ping, vérifiés (IPv4, /20 à /30,
// forme canonique, sans doublon, PingMaxAdresses adresses au plus en tout).
func PrefixesPing(liste []string) ([]netip.Prefix, error) {
	vu := map[netip.Prefix]bool{}
	var out []netip.Prefix
	total := 0
	for _, s := range liste {
		p, err := netip.ParsePrefix(strings.TrimSpace(s))
		if err != nil || !p.Addr().Is4() || p != p.Masked() || p.Bits() < PingBitsMin || p.Bits() > 30 {
			return nil, fmt.Errorf("scan ping : %q n'est pas un sous-réseau IPv4 de /20 à /30", s)
		}
		if vu[p] {
			continue
		}
		vu[p] = true
		total += taille(p)
		if total > PingMaxAdresses {
			return nil, fmt.Errorf("scan ping : %d adresses au plus en tout", PingMaxAdresses)
		}
		out = append(out, p)
	}
	return out, nil
}

// VoisinsPour : la machine lit-elle ses voisins ? (IPAM actif, source
// cochée, machine non exclue).
func (r Reglages) VoisinsPour(machine string) bool {
	if !r.Actif || !r.Voisins {
		return false
	}
	for _, m := range r.VoisinsExclus {
		if m == machine {
			return false
		}
	}
	return true
}

// Lire : réglages en base (défaut s'ils sont absents ou abîmés).
func Lire(ctx context.Context, db *sql.DB) (Reglages, error) {
	r := Defaut()
	var s string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, Cle).Scan(&s)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	if err != nil {
		return Defaut(), err
	}
	dec := json.NewDecoder(strings.NewReader(s))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil || r.Valider() != nil {
		return Defaut(), fmt.Errorf("réglages de l'IPAM abîmés en base")
	}
	return r, nil
}

// Actif : l'IPAM est-il activé ? (faux si la base ne répond pas).
func Actif(ctx context.Context, db *sql.DB) bool {
	r, err := Lire(ctx, db)
	return err == nil && r.Actif
}

// Limites : plafonds tirés de la taille du parc (évolutif, comme
// config.DimensionsPour) : 100 adresses par machine, 5 000 au moins ;
// 4 sous-réseaux par machine, 200 au moins.
type Limites struct {
	Adresses int
	Reseaux  int
}

// LimitesPour : plafonds pour n machines.
func LimitesPour(n int) Limites {
	return Limites{Adresses: max(5000, n*100), Reseaux: max(200, n*4)}
}

// Taille de la page de la liste d'adresses.
const ParPage = 200

// --- Adresses sur 16 octets ---------------------------------------------------------

// octets : adresse sur 16 octets (IPv4 écrite dans IPv6), pour le tri et
// les plages.
func octets(a netip.Addr) []byte {
	b := a.Unmap().As16() // IPv4 : ::ffff:a.b.c.d
	return b[:]
}

// depuisOctets : inverse de octets.
func depuisOctets(b []byte) netip.Addr {
	if len(b) != 16 {
		return netip.Addr{}
	}
	return netip.AddrFrom16([16]byte(b)).Unmap()
}

// bornes : première et dernière adresse d'un préfixe (16 octets).
func bornes(p netip.Prefix) (debut, fin []byte) {
	p = p.Masked()
	d := p.Addr()
	b := d.As16()
	bits := p.Bits()
	if d.Is4() {
		bits += 96
	}
	f := b
	for i := bits; i < 128; i++ {
		f[i/8] |= 1 << (7 - i%8)
	}
	return octets(d), octets(netip.AddrFrom16(f))
}

// taille : nombre d'adresses utilisables (IPv4 : sans réseau ni diffusion
// au-dessous de /31) ; -1 pour un IPv6 (on compte seulement les vues).
func taille(p netip.Prefix) int {
	if !p.Addr().Is4() {
		return -1
	}
	n := 1 << (32 - p.Bits())
	if p.Bits() <= 30 {
		n -= 2
	}
	return n
}

// ReseauGarde : un préfixe envoyé par un agent devient-il un sous-réseau ?
// IPv4 de /8 à /30, IPv6 de /32 à /64 (un /128 ou un /32 IPv4 n'est que
// l'adresse elle-même).
func ReseauGarde(p netip.Prefix) bool {
	if p.Addr().Is4() {
		return p.Bits() >= 8 && p.Bits() <= 30
	}
	return p.Bits() >= 32 && p.Bits() <= 64
}

// privee : réseau privé (RFC 1918, ULA, CGNAT) : toujours gardé. Un réseau
// public (VPS chez un hébergeur) n'est gardé que si deux machines du parc
// au moins y sont : sinon ce n'est que le réseau de l'hébergeur.
// Privee : adresse privée (RFC 1918, ULA fc00::/7, CGNAT 100.64/10) ; les
// autres sont publiques (filtre « Type » de la liste de toutes les adresses).
func Privee(a netip.Addr) bool { return privee(a) }

func privee(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsPrivate() || cgnat.Contains(a)
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")
