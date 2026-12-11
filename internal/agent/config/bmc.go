// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Cartes de gestion des serveurs (BMC : iDRAC, iLO, XClarity, Supermicro…)
// lues par le collecteur (SPEC § 199) : clé « bmc » de la configuration du
// collecteur, réglée dans l'interface (page du collecteur, onglet
// Collecte). Lecture seule : santé, alimentation, températures,
// ventilateurs, consommation. Jamais d'action (ni marche / arrêt, ni
// console) : le compte demandé est un compte en lecture seule.
//
// Deux façons de lire :
//   - « redfish » : API HTTPS standard des cartes récentes (iDRAC 7 à jour,
//     8, 9 ; iLO 4 à jour, 5, 6, 7 ; Supermicro X10 et plus ; Lenovo
//     XClarity ; OpenBMC…) ;
//   - « ipmi » : IPMI 2.0 sur le réseau (UDP 623), pour les cartes plus
//     anciennes sans Redfish.

// Bmc : une carte de gestion à lire.
type Bmc struct {
	Machine   string `json:"machine"`   // équipement rattaché (instance)
	Protocole string `json:"protocole"` // « redfish » ou « ipmi »
	// Adresse : redfish : https://hôte-du-LAN[:port] ; ipmi : adresse IP
	// du LAN, port facultatif (623 par défaut).
	Adresse     string `json:"adresse"`
	Utilisateur string `json:"utilisateur"`
	// MotDePasse : chiffré sur le serveur, déchiffré à l'envoi au collecteur.
	MotDePasse string `json:"mot_de_passe"`
	// Empreinte : SHA-256 (hexadécimal) du certificat (redfish). Vide :
	// certificat non vérifié (cartes au certificat fait maison) ;
	// l'interface propose d'épingler celui vu par le collecteur.
	Empreinte  string `json:"empreinte,omitempty"`
	Intervalle Duree  `json:"intervalle,omitempty"` // 1 à 15 min (défaut 2 min)
}

// Bornes des cartes de gestion.
const (
	// CapaciteBmc : annoncée par un collecteur qui comprend la clé « bmc »
	// (un plus ancien refuserait toute sa configuration).
	CapaciteBmc          = "bmc"
	MaxBmc               = 20
	IntervalleBmcDefaut  = 2 * time.Minute
	ProtocoleRedfish     = "redfish"
	ProtocoleIPMI        = "ipmi"
	PortIPMI             = 623
	longueurMaxIdentBmc  = 64
	longueurMaxSecretBmc = 128
)

// AdresseRedfish : https://hôte[:port], sans chemin, sans identifiant.
func AdresseRedfish(s string) (*url.URL, error) {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, errors.New("adresse https://hôte[:port] attendue")
	}
	if u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return nil, errors.New("adresse sans identifiant, chemin ni « ? » : https://hôte[:port]")
	}
	if _, err := hoteDuLAN(u.Host, true); err != nil {
		return nil, err
	}
	return u, nil
}

// AdresseIPMI : adresse IP du LAN (port facultatif). Pas de nom d'hôte :
// la connexion UDP de la bibliothèque IPMI ne passe pas par le contrôle
// de l'adresse jointe (ControleLAN).
func AdresseIPMI(s string) (netip.AddrPort, error) {
	if ap, err := netip.ParseAddrPort(s); err == nil {
		if !AdressePrivee(ap.Addr()) || ap.Port() == 0 {
			return netip.AddrPort{}, errors.New("adresse IP du LAN attendue")
		}
		return ap, nil
	}
	a, err := netip.ParseAddr(strings.Trim(s, "[]"))
	if err != nil || !AdressePrivee(a) {
		return netip.AddrPort{}, errors.New("adresse IP du LAN attendue (pas de nom d'hôte en IPMI)")
	}
	return netip.AddrPortFrom(a, PortIPMI), nil
}

// texteBmc : identifiant ou mot de passe acceptable (pas de caractère de
// contrôle ; le mot de passe peut être encore chiffré).
func texteBmc(s string, max int) bool {
	if s == "" || len(s) > max {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// validerBmc : équipements rattachés, adresses du LAN, identifiants.
// Les messages ne recopient jamais le mot de passe.
func validerBmc(bs []Bmc, connus map[string]bool) error {
	if len(bs) > MaxBmc {
		return fmt.Errorf("cartes de gestion : %d au plus", MaxBmc)
	}
	vus := map[string]bool{}
	for _, b := range bs {
		quoi := "carte de gestion de " + b.Machine
		switch {
		case !reNomEquipement.MatchString(b.Machine) || (len(connus) > 0 && !connus[b.Machine]):
			return fmt.Errorf("carte de gestion : %q n'est pas un équipement rattaché à ce collecteur (le rattacher d'abord : bloc « Équipements relevés » de la page du collecteur)", b.Machine)
		case vus[b.Machine]:
			return fmt.Errorf("%s : en double (une carte par équipement)", quoi)
		case b.Intervalle != 0 && (time.Duration(b.Intervalle) < time.Minute || time.Duration(b.Intervalle) > 15*time.Minute):
			return fmt.Errorf("%s : intervalle de 1 à 15 min", quoi)
		case !texteBmc(b.Utilisateur, longueurMaxIdentBmc):
			return fmt.Errorf("%s : utilisateur de 1 à %d caractères", quoi, longueurMaxIdentBmc)
		}
		if strings.HasPrefix(b.MotDePasse, PrefixeSecretChiffre) {
			if len(b.MotDePasse) > tailleMaxSecretChiffre {
				return fmt.Errorf("%s : mot de passe invalide", quoi)
			}
		} else if !texteBmc(b.MotDePasse, longueurMaxSecretBmc) {
			return fmt.Errorf("%s : mot de passe de 1 à %d caractères", quoi, longueurMaxSecretBmc)
		}
		switch b.Protocole {
		case ProtocoleRedfish:
			if _, err := AdresseRedfish(b.Adresse); err != nil {
				return fmt.Errorf("%s : %w", quoi, err)
			}
			if b.Empreinte != "" && !reEmpreinte.MatchString(b.Empreinte) {
				return fmt.Errorf("%s : empreinte SHA-256 en hexadécimal (64 caractères)", quoi)
			}
		case ProtocoleIPMI:
			if _, err := AdresseIPMI(b.Adresse); err != nil {
				return fmt.Errorf("%s : %w", quoi, err)
			}
			if b.Empreinte != "" {
				return fmt.Errorf("%s : pas d'empreinte en IPMI", quoi)
			}
			if !strings.HasPrefix(b.MotDePasse, PrefixeSecretChiffre) && len(b.MotDePasse) > 20 {
				return fmt.Errorf("%s : mot de passe IPMI de 20 caractères au plus", quoi)
			}
		default:
			return fmt.Errorf("%s : protocole « redfish » ou « ipmi »", quoi)
		}
		vus[b.Machine] = true
	}
	return nil
}

// PortBmc : port joint (affichage).
func PortBmc(b Bmc) string {
	if b.Protocole == ProtocoleIPMI {
		if ap, err := AdresseIPMI(b.Adresse); err == nil {
			return strconv.Itoa(int(ap.Port()))
		}
		return strconv.Itoa(PortIPMI)
	}
	if u, err := url.Parse(b.Adresse); err == nil && u.Port() != "" {
		return u.Port()
	}
	return "443"
}
