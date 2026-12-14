// SPDX-License-Identifier: GPL-3.0-or-later

package protocole

import (
	"errors"
	"net/netip"
	"strconv"
	"strings"
)

// Classements horaires du trafic web (SPEC § 219, lot 3).
//
// Chaque heure, l'agent envoie par site les chemins, clients, logiciels et
// codes les plus fréquents (comptés sur place, mémoire bornée). Le serveur
// les range en base, 30 jours, et calcule les pays des clients. Rien n'est
// envoyé si le réglage « Chemins, adresses et défilé » est décoché.

// CheminTraficWebHeure : POST JSON (TraficWebHeure).
const CheminTraficWebHeure = "/api/agent/v1/web/heures"

// Bornes d'un envoi.
const (
	HeureWebSites   = 10        // sites par envoi (une heure peut partir en plusieurs envois)
	HeureWebChemins = 20        // chemins par site
	HeureWebClients = 50        // clients par site (le serveur en garde 20 ; les 50 servent aux pays)
	HeureWebListe   = 20        // logiciels, codes
	TailleHeureWeb  = 128 << 10 // corps JSON accepté par le serveur
)

// TraficWebHeure : classements d'une heure finie, pour quelques sites.
type TraficWebHeure struct {
	Heure int64                `json:"heure"` // début de l'heure, secondes Unix (multiple de 3600, horloge de l'agent)
	Sites []TraficWebHeureSite `json:"sites"`
}

// TraficWebHeureSite : classements d'un site pendant l'heure.
type TraficWebHeureSite struct {
	Site      string         `json:"site"`
	Serveur   string         `json:"serveur"`
	Requetes  int            `json:"requetes"` // requêtes comptées
	Chemins   []DirectCompte `json:"chemins,omitempty"`
	Clients   []DirectCompte `json:"clients,omitempty"`
	Logiciels []DirectCompte `json:"logiciels,omitempty"`
	Codes     []DirectCompte `json:"codes,omitempty"`
	// PaysSeulement : réglage « Adresses non gardées » : les clients sont
	// des blocs (192.0.2.x, IPv6 en /48) qui ne servent qu'au calcul des
	// pays ; le serveur ne les garde pas.
	PaysSeulement bool `json:"pays_seulement,omitempty"`
}

// Valider : bornes d'un envoi reçu ; textes nettoyés (une ligne, sans
// caractère de contrôle, longueur bornée) ; clients : adresses ou blocs
// seulement.
func (h *TraficWebHeure) Valider() error {
	if h.Heure <= 0 || h.Heure%3600 != 0 {
		return errors.New("heure invalide (multiple de 3600 attendu)")
	}
	if len(h.Sites) == 0 || len(h.Sites) > HeureWebSites {
		return errors.New("nombre de sites invalide")
	}
	for i := range h.Sites {
		s := &h.Sites[i]
		if s.Requetes < 0 || s.Requetes > 1e9 || len(s.Chemins) > HeureWebChemins || len(s.Clients) > HeureWebClients ||
			len(s.Logiciels) > HeureWebListe || len(s.Codes) > HeureWebListe {
			return errors.New("site hors bornes")
		}
		s.Site, s.Serveur = texteDirect(s.Site), texteDirect(s.Serveur)
		if s.Site == "" {
			return errors.New("site sans nom")
		}
		for _, l := range []*[]DirectCompte{&s.Chemins, &s.Clients, &s.Logiciels, &s.Codes} {
			for j := range *l {
				c := &(*l)[j]
				if c.N <= 0 || c.N > 1e9 || c.E4xx < 0 || c.E4xx > c.N {
					return errors.New("classement hors bornes")
				}
				if l == &s.Chemins {
					c.Nom = texteBorne(c.Nom, DirectWebChemin)
				} else {
					c.Nom = texteDirect(c.Nom)
				}
				if c.Nom == "" {
					return errors.New("entrée sans nom")
				}
			}
		}
		for _, c := range s.Clients {
			if _, ok := AdresseClient(c.Nom); !ok {
				return errors.New("client : adresse attendue")
			}
		}
	}
	return nil
}

// AdresseClient : adresse d'un client telle que l'agent l'envoie (entière,
// « 192.0.2.x » ou « 2001:db8:1::/48 ») ; l'adresse à chercher dans la
// GeoIP (192.0.2.0, 2001:db8:1::).
func AdresseClient(client string) (netip.Addr, bool) {
	if strings.HasSuffix(client, ".x") {
		client = strings.TrimSuffix(client, "x") + "0"
	}
	if p, err := netip.ParsePrefix(client); err == nil {
		return p.Addr(), true
	}
	a, err := netip.ParseAddr(client)
	return a, err == nil
}

// MasquerClient : adresse d'un client masquée comme le fait l'agent
// (IPv4 sans le dernier nombre, IPv6 en /48) ; un bloc déjà masqué reste
// tel quel. Faux : pas une adresse.
func MasquerClient(client string) (string, bool) {
	if strings.HasSuffix(client, ".x") || strings.Contains(client, "/") {
		_, ok := AdresseClient(client)
		return client, ok
	}
	a, err := netip.ParseAddr(client)
	if err != nil {
		return "", false
	}
	a = a.Unmap()
	if a.Is4() {
		b := a.As4()
		return strconv.Itoa(int(b[0])) + "." + strconv.Itoa(int(b[1])) + "." + strconv.Itoa(int(b[2])) + ".x", true
	}
	p, _ := a.Prefix(48)
	return p.String(), true
}
