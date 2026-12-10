// SPDX-License-Identifier: GPL-3.0-or-later

// Package leazone : lecture du serveur DNS/DHCP Leazone par le collecteur
// (SPEC § 163), pour l'IPAM : étendues DHCP (réseau, nom, VLAN, plage) et
// baux (adresse, MAC, nom d'hôte), et VLAN du serveur (numéro, nom, réseaux
// de ses interfaces, SPEC § 166). Lecture seule : trois GET de l'API
// (/api/v1/dhcp/scopes, /api/v1/dhcp/leases et /api/v1/vlans) avec un
// jeton d'API.
//
// Seul le format des réponses est repris de l'API de Leazone (fichier
// api/openapi.yaml de Leazone) ; aucun code n'en est copié.
package leazone

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/collecteur/jsonborne"
)

// Bornes d'une lecture (protection mémoire et nombre de séries).
const (
	// tailleMaxReponse : réponse JSON lue au plus (un bail fait ~500
	// octets : 8 Mio laissent la place à plus de 15 000 baux).
	tailleMaxReponse = 8 << 20
	maxEtendues      = 500
	maxBaux          = 10000
	// maxVLANs : VLAN lus au plus (4 094 numéros possibles) ; maxReseauxVLAN :
	// adresses gardées par interface ; maxInterfacesVLAN : interfaces
	// gardées par VLAN ; maxSeriesVLAN : séries VLAN d'un relevé au plus.
	maxVLANs          = 4094
	maxReseauxVLAN    = 32
	maxInterfacesVLAN = 16
	maxSeriesVLAN     = 4096
	// tailleMaxVLANs : réponse de /vlans lue au plus (SPEC § 181, revue du
	// 10/12) : un VLAN fait ~250 octets, 4 094 VLAN tiennent en ~1 Mio.
	tailleMaxVLANs = 2 << 20
)

// controleLAN : contrôle de l'adresse jointe (remplacé dans les tests, dont
// le faux Leazone écoute sur la boucle locale).
var controleLAN = config.ControleLAN

// Client : accès à l'API d'un serveur Leazone.
type Client struct {
	cfg  config.Leazone
	http *http.Client
}

// Nouveau prépare le client : TLS 1.2 au moins, certificat vérifié ou
// épinglé par son empreinte (certificat fait maison) ; pas de proxy, pas de
// redirection, adresse du LAN seulement.
func Nouveau(cfg config.Leazone) *Client {
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.Empreinte != "" {
		attendue := cfg.Empreinte
		// #nosec G402 -- vérification remplacée par l'empreinte épinglée
		// (VerifyConnection ci-dessous) : plus stricte qu'une CA.
		tlsCfg.InsecureSkipVerify = true
		// VerifyConnection : appelée à chaque connexion, y compris une
		// session TLS reprise (comme pour UniFi).
		tlsCfg.VerifyConnection = func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("aucun certificat")
			}
			h := sha256.Sum256(cs.PeerCertificates[0].Raw)
			if hex.EncodeToString(h[:]) != attendue {
				return errEmpreinte
			}
			return nil
		}
	}
	// Adresse réellement jointe : du LAN seulement, même donnée par un nom.
	d := &net.Dialer{Timeout: 10 * time.Second, Control: controleLAN}
	return &Client{cfg: cfg, http: &http.Client{Timeout: 30 * time.Second,
		Transport: &http.Transport{Proxy: nil, DialContext: d.DialContext, TLSClientConfig: tlsCfg,
			MaxIdleConns: 2, IdleConnTimeout: time.Minute},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// Fermer : connexions rendues.
func (c *Client) Fermer() { c.http.CloseIdleConnections() }

// errSecret : jeton resté chiffré (le serveur ne l'a pas déchiffré).
var errSecret = errors.New("jeton Leazone non déchiffré par le serveur")

// lire : GET d'un point de l'API ; la liste lue (« items » ou liste nue)
// passe élément par élément dans garder. Le jeton ne part que dans
// l'en-tête Authorization : il n'apparaît dans aucune erreur.
func lire[T any](ctx context.Context, c *Client, chemin string, garder func(T)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.Adresse+"/api/v1"+chemin, nil)
	if err != nil {
		return errors.New("Leazone : adresse invalide")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.cfg.Jeton)
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("Leazone : %w", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return errJeton
	case resp.StatusCode == http.StatusForbidden:
		return errDroits
	case resp.StatusCode == http.StatusNotFound:
		return fmt.Errorf("%w : %s → HTTP 404", errAbsent, chemin)
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("Leazone : %s → HTTP %d", chemin, resp.StatusCode)
	}
	taille := int64(tailleMaxReponse)
	if chemin == "/vlans" {
		taille = tailleMaxVLANs
	}
	lim := &io.LimitedReader{R: resp.Body, N: taille + 1}
	if err := lireListe(json.NewDecoder(lim), garder); err != nil {
		if lim.N <= 0 {
			return fmt.Errorf("%w (trop grande)", errReponse)
		}
		return fmt.Errorf("%w : %w", errReponse, err)
	}
	return nil
}

// lireListe : réponse « {"items": [...]} » (API actuelle) ou liste nue,
// lue un élément à la fois (la réponse entière n'est jamais gardée).
func lireListe[T any](dec *json.Decoder, garder func(T)) error {
	t, err := dec.Token()
	if err != nil {
		return err
	}
	if t == json.Delim('[') {
		return elements(dec, garder)
	}
	if t != json.Delim('{') {
		return errors.New("objet ou liste attendu")
	}
	for dec.More() {
		cle, err := dec.Token()
		if err != nil {
			return err
		}
		if cle != "items" {
			var autre json.RawMessage
			if err := dec.Decode(&autre); err != nil {
				return err
			}
			continue
		}
		t, err := dec.Token()
		if err != nil {
			return err
		}
		if t == nil {
			continue // « items »: null
		}
		if t != json.Delim('[') {
			return errors.New("« items » : liste attendue")
		}
		if err := elements(dec, garder); err != nil {
			return err
		}
	}
	_, err = dec.Token() // « } »
	return err
}

// elements : éléments d'une liste déjà ouverte, jusqu'au « ] ».
func elements[T any](dec *json.Decoder, garder func(T)) error {
	for dec.More() {
		var e T
		if err := dec.Decode(&e); err != nil {
			return err
		}
		garder(e)
	}
	_, err := dec.Token() // « ] »
	return err
}

// --- Données de l'API (champs utiles seulement) -----------------------------

// Etendue : une étendue DHCP (schéma « Scope » de Leazone).
type Etendue struct {
	ID     string      `json:"id"`
	Nom    string      `json:"name"`
	VLAN   json.Number `json:"vlanId"` // entier ou null
	Reseau string      `json:"network"`
	Debut  string      `json:"rangeStart"`
	Fin    string      `json:"rangeEnd"`
}

// Bail : un bail DHCP (schéma « Lease » de Leazone).
type Bail struct {
	Etendue string      `json:"scopeId"`
	VLAN    json.Number `json:"vlanId"`
	IP      string      `json:"ip"`
	MAC     string      `json:"mac"`
	NomHote string      `json:"hostname"`
	Etat    string      `json:"state"`
	Reserve bool        `json:"reserved"`
}

// VLAN : un VLAN vu par Leazone (schéma « VlanOverview ») : numéro, nom
// donné dans Leazone (vide s'il n'en a pas) et interfaces du serveur qui le
// portent, avec leurs adresses (CIDR, ex. « 192.168.40.251/24 »).
type VLAN struct {
	Numero     int            `json:"vlanId"`
	Nom        string         `json:"name"`
	Interfaces InterfacesVLAN `json:"interfaces"`
}

// InterfaceVLAN : une interface du serveur qui porte le VLAN.
type InterfaceVLAN struct {
	Adresses AdressesVLAN `json:"addresses"`
}

// Listes d'un VLAN bornées dès le décodage (SPEC § 181, revue du 10/12) :
// maxVLANs bornait les VLAN mais pas leurs listes ; un seul VLAN de 8 Mio
// donnait 2,8 millions d'interfaces (200 Mio). Au-delà de la borne, les
// éléments sont lus et jetés sans allocation.
type (
	InterfacesVLAN []InterfaceVLAN
	AdressesVLAN   []string
)

func (l *InterfacesVLAN) UnmarshalJSON(b []byte) (err error) {
	*l, err = jsonborne.Liste[InterfaceVLAN](b, maxInterfacesVLAN)
	return err
}

func (l *AdressesVLAN) UnmarshalJSON(b []byte) (err error) {
	*l, err = jsonborne.Liste[string](b, maxReseauxVLAN)
	return err
}

// LireVLANs : VLAN du serveur (GET /vlans), bornés. Un Leazone sans ce
// point (404) rend une liste vide, sans erreur : étendues et baux restent
// lus.
func (c *Client) LireVLANs(ctx context.Context) ([]VLAN, error) {
	var vlans []VLAN
	err := lire(ctx, c, "/vlans", func(v VLAN) {
		if len(vlans) < maxVLANs {
			vlans = append(vlans, v)
		}
	})
	if errors.Is(err, errAbsent) {
		return nil, nil
	}
	return vlans, err
}

// Lire : étendues puis baux (« bound » et réservations seulement), bornés.
func (c *Client) Lire(ctx context.Context) ([]Etendue, []Bail, error) {
	var etendues []Etendue
	err := lire(ctx, c, "/dhcp/scopes", func(e Etendue) {
		if len(etendues) < maxEtendues {
			etendues = append(etendues, e)
		}
	})
	if err != nil {
		return nil, nil, err
	}
	var baux []Bail
	err = lire(ctx, c, "/dhcp/leases", func(b Bail) {
		if len(baux) < maxBaux && (b.Etat == "bound" || b.Reserve) {
			baux = append(baux, b)
		}
	})
	if err != nil {
		return nil, nil, err
	}
	return etendues, baux, nil
}
