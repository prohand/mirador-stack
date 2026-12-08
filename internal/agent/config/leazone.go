// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strings"
	"time"
)

// IPAM, étape 2 (SPEC § 163) : réglages du collecteur pour le serveur DHCP
// Leazone (clé « leazone ») et pour le scan ping (clé « ipam_ping »).

// Leazone : serveur DNS/DHCP Leazone (projet de l'utilisateur), lu par son
// API en lecture seule : étendues et baux DHCP.
type Leazone struct {
	Machine string `json:"machine"` // équipement rattaché (instance)
	Adresse string `json:"adresse"` // https://IP-ou-nom-du-LAN[:port]
	// Jeton : jeton d'API Leazone (« lz_… », d'un compte « readonly »
	// conseillé), chiffré sur le serveur, déchiffré à l'envoi au collecteur.
	Jeton string `json:"jeton"`
	// Empreinte : SHA-256 (hexadécimal) du certificat de Leazone, pour un
	// certificat fait maison ; vide = certificat vérifié normalement.
	Empreinte  string `json:"empreinte,omitempty"`
	Intervalle Duree  `json:"intervalle,omitempty"` // 1 à 30 min (défaut 5 min)
}

// Bornes de Leazone et du scan ping.
const (
	IntervalleLeazoneDefaut = 5 * time.Minute
	IntervallePingDefaut    = time.Hour
	// MaxAdressesPing : adresses scannées au plus, tous réseaux compris
	// (16 /24, ou un /20).
	MaxAdressesPing = 4096
	// CapaciteLeazone, CapaciteIpamPing : annoncées par un collecteur qui
	// comprend les clés « leazone » et « ipam_ping » (un plus ancien
	// refuserait toute sa configuration, comme pour le NetFlow).
	CapaciteLeazone  = "leazone"
	CapaciteIpamPing = "ipam_ping"
)

// reJetonLeazone : forme d'un jeton Leazone (« lz_<préfixe>_<secret> »).
var reJetonLeazone = regexp.MustCompile(`^lz_[A-Za-z0-9]{1,64}_[A-Za-z0-9]{8,200}$`)

// validerLeazone : équipement rattaché, adresse https du LAN, jeton.
// Les messages ne recopient jamais le jeton.
func validerLeazone(l *Leazone, connus map[string]bool) error {
	if l == nil {
		return nil
	}
	if !reNomEquipement.MatchString(l.Machine) || (len(connus) > 0 && !connus[l.Machine]) {
		return fmt.Errorf("leazone : %q n'est pas un équipement rattaché à ce collecteur (le rattacher d'abord : bloc « Équipements relevés » de la page du collecteur)", l.Machine)
	}
	reste, ok := strings.CutPrefix(l.Adresse, "https://")
	if !ok || strings.ContainsAny(reste, "/?#@") {
		return errors.New("leazone : adresse https://hôte[:port] attendue (sans chemin)")
	}
	if _, err := hoteDuLAN(reste, true); err != nil {
		return fmt.Errorf("leazone : %w", err)
	}
	switch {
	case strings.HasPrefix(l.Jeton, PrefixeSecretChiffre):
		if len(l.Jeton) > tailleMaxSecretChiffre {
			return errors.New("leazone : jeton invalide")
		}
	case !reJetonLeazone.MatchString(l.Jeton):
		return errors.New("leazone : jeton d'API Leazone attendu (« lz_… »)")
	}
	switch {
	case l.Empreinte != "" && !reEmpreinte.MatchString(l.Empreinte):
		return errors.New("leazone : empreinte SHA-256 en hexadécimal (64 caractères) attendue")
	case l.Intervalle != 0 && (time.Duration(l.Intervalle) < time.Minute || time.Duration(l.Intervalle) > 30*time.Minute):
		return errors.New("leazone : intervalle de 1 à 30 min")
	}
	return nil
}

// PingIPAM : scan ping des sous-réseaux de l'IPAM (posé par le serveur).
type PingIPAM struct {
	Reseaux    []string `json:"reseaux"`              // réseaux IPv4 (CIDR)
	Intervalle Duree    `json:"intervalle,omitempty"` // 1 h à 24 h (défaut 1 h)
}

// Adresses : adresses à pinguer, contrôlées (IPv4 seulement, 4 096 au plus
// en tout, ni boucle locale, ni lien local, ni multidiffusion), sans
// doublon, dans l'ordre. L'adresse du réseau et celle de diffusion sont
// sautées (sauf /31 et /32, qui n'en ont pas).
func (p *PingIPAM) Adresses() ([]netip.Addr, error) {
	if p.Intervalle != 0 && (time.Duration(p.Intervalle) < time.Hour || time.Duration(p.Intervalle) > 24*time.Hour) {
		return nil, errors.New("ipam_ping : intervalle de 1 h à 24 h")
	}
	total := 0
	var reseaux []netip.Prefix
	for _, r := range p.Reseaux {
		pr, err := netip.ParsePrefix(r)
		if err != nil || !pr.Addr().Is4() {
			return nil, fmt.Errorf("ipam_ping : %q n'est pas un réseau IPv4 (ex. 192.168.1.0/24)", r)
		}
		pr = pr.Masked()
		if pr.Bits() < 20 { // plus de 4 096 adresses à lui seul
			return nil, fmt.Errorf("ipam_ping : %s : %d adresses au plus en tout", r, MaxAdressesPing)
		}
		if pingInterdit(pr.Addr()) || pingInterdit(derniereAdresse(pr)) {
			return nil, fmt.Errorf("ipam_ping : %s : boucle locale, lien local ou multidiffusion refusés", r)
		}
		total += 1 << (32 - pr.Bits())
		if total > MaxAdressesPing {
			return nil, fmt.Errorf("ipam_ping : %d adresses au plus en tout", MaxAdressesPing)
		}
		reseaux = append(reseaux, pr)
	}
	vues := map[netip.Addr]bool{}
	out := make([]netip.Addr, 0, total)
	for _, pr := range reseaux {
		premiere, derniere := pr.Addr(), derniereAdresse(pr)
		if pr.Bits() <= 30 {
			premiere, derniere = premiere.Next(), derniere.Prev()
		}
		for a := premiere; a.IsValid() && a.Compare(derniere) <= 0; a = a.Next() {
			if !vues[a] {
				vues[a] = true
				out = append(out, a)
			}
		}
	}
	return out, nil
}

// reservesPing : réseaux jamais pingués (« ce réseau », boucle locale, lien
// local, multidiffusion, réservé et diffusion générale).
var reservesPing = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("224.0.0.0/4"), netip.MustParsePrefix("240.0.0.0/4"),
}

// pingInterdit : adresse dans un réseau de reservesPing. Ces réseaux sont
// tous plus grands qu'un /20 : contrôler la première et la dernière
// adresse d'un réseau scanné suffit.
func pingInterdit(a netip.Addr) bool {
	for _, p := range reservesPing {
		if p.Contains(a) {
			return true
		}
	}
	return false
}
