// SPDX-License-Identifier: GPL-3.0-or-later

// Package unifi : lecture du contrôleur UniFi Network par le collecteur
// (SPEC § 23.16), à la place d'unpoller. Lecture seule (GET de l'API
// « stat »), métriques aux noms d'unpoller : règles et tableau « UniFi »
// inchangés.
package unifi

import (
	"bytes"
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
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/collecteur/jsonborne"
)

// tailleMaxReponse : réponse JSON du contrôleur lue au plus.
const tailleMaxReponse = 16 << 20

// controleLAN : contrôle de l'adresse jointe (remplacé dans les tests, dont
// le faux contrôleur écoute sur la boucle locale).
var controleLAN = config.ControleLAN

// Client : session vers un contrôleur (UniFi OS ou logiciel classique).
type Client struct {
	cfg     config.UniFi
	http    *http.Client
	prefixe string // « /proxy/network » (UniFi OS) ou « »
	csrf    string // UniFi OS : jeton à renvoyer
	// connecte : session ouverte, gardée d'un relevé à l'autre (relecture
	// du 21/11 : une connexion au compte par relevé, jamais fermée, soit
	// 1 440 sessions par jour sur le contrôleur).
	connecte bool
	// connus : clients connus nommés de chaque site, relus au plus toutes
	// les rythmeConnus (SPEC § 187).
	connus map[string]cacheConnus
}

// cacheConnus : clients connus nommés d'un site, et l'heure de leur lecture.
type cacheConnus struct {
	le    time.Time
	liste []ClientConnu
}

// errSession : le contrôleur refuse la session (expirée) : se reconnecter.
var errSession = errors.New("contrôleur UniFi : session refusée")

// Nouveau prépare le client : certificat vérifié, ou épinglé par son
// empreinte (certificat fait maison) ; pas de proxy, pas de redirection.
func Nouveau(cfg config.UniFi) *Client {
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.Empreinte != "" {
		attendue := cfg.Empreinte
		// #nosec G402 -- vérification remplacée par l'empreinte épinglée
		// (VerifyConnection ci-dessous) : plus stricte qu'une CA.
		tlsCfg.InsecureSkipVerify = true
		// VerifyConnection : appelée à chaque connexion, y compris une
		// session TLS reprise (VerifyPeerCertificate ne l'est pas).
		tlsCfg.VerifyConnection = func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("aucun certificat")
			}
			h := sha256.Sum256(cs.PeerCertificates[0].Raw)
			if hex.EncodeToString(h[:]) != attendue {
				return errors.New("certificat du contrôleur différent de l'empreinte épinglée")
			}
			return nil
		}
	}
	jar, _ := cookiejar.New(nil)
	// Adresse réellement jointe : du LAN seulement, même donnée par un nom
	// (revue du 28/11).
	d := &net.Dialer{Timeout: 10 * time.Second, Control: controleLAN}
	return &Client{cfg: cfg, http: &http.Client{Timeout: 20 * time.Second, Jar: jar,
		Transport: &http.Transport{Proxy: nil, DialContext: d.DialContext, TLSClientConfig: tlsCfg,
			MaxIdleConns: 2, IdleConnTimeout: time.Minute},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// Fermer : connexions rendues.
func (c *Client) Fermer() { c.http.CloseIdleConnections() }

// Deconnecter : ferme la session du compte local (au mieux, sans erreur),
// puis rend les connexions.
func (c *Client) Deconnecter(ctx context.Context) {
	if c.connecte && c.cfg.CleAPI == "" {
		chemin := "/api/logout"
		if c.prefixe != "" {
			chemin = "/api/auth/logout"
		}
		_, _, _ = c.poster(ctx, chemin, []byte("{}"))
	}
	c.connecte = false
	c.Fermer()
}

// Connecter : clé API (UniFi OS), sinon compte local : UniFi OS
// (/api/auth/login) puis, s'il n'existe pas, contrôleur classique (/api/login).
func (c *Client) Connecter(ctx context.Context) error {
	if c.cfg.CleAPI != "" {
		c.prefixe = "/proxy/network"
		return nil
	}
	corps, _ := json.Marshal(map[string]any{"username": c.cfg.Utilisateur, "password": c.cfg.MotDePasse, "remember": false})
	code, entetes, err := c.poster(ctx, "/api/auth/login", corps)
	if err != nil {
		return err
	}
	switch {
	case code == http.StatusOK:
		c.prefixe, c.csrf = "/proxy/network", entetes.Get("X-Csrf-Token")
		return nil
	case code == http.StatusNotFound:
		code, _, err = c.poster(ctx, "/api/login", corps)
		if err != nil {
			return err
		}
		if code == http.StatusOK {
			c.prefixe = ""
			return nil
		}
	}
	if code == http.StatusUnauthorized || code == http.StatusForbidden || code == http.StatusBadRequest {
		return errors.New("contrôleur UniFi : compte refusé")
	}
	return fmt.Errorf("contrôleur UniFi : connexion refusée (HTTP %d)", code)
}

func (c *Client) poster(ctx context.Context, chemin string, corps []byte) (int, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.Adresse+chemin, bytes.NewReader(corps))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.csrf != "" {
		req.Header.Set("X-Csrf-Token", c.csrf)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	return resp.StatusCode, resp.Header, nil
}

// lire : GET d'un point de l'API ; « data » de la réponse ajouté à liste,
// max éléments au plus (les suivants sont lus et jetés, SPEC § 181, revue
// du 10/12). Fonction et non méthode : Go n'a pas de méthode générique.
func lire[T any](ctx context.Context, c *Client, chemin string, liste *[]T, max int) error {
	return lireSi(ctx, c, chemin, liste, max, nil)
}

// lireSi : comme lire, en ne gardant que les éléments acceptés par garder
// (nil : tous). max borne les éléments décodés, gardés ou non.
func lireSi[T any](ctx context.Context, c *Client, chemin string, liste *[]T, max int, garder func(T) bool) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.Adresse+c.prefixe+chemin, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if c.cfg.CleAPI != "" {
		req.Header.Set("X-API-KEY", c.cfg.CleAPI)
	}
	if c.csrf != "" {
		req.Header.Set("X-Csrf-Token", c.csrf)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) && c.cfg.CleAPI == "" {
		return errSession
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("contrôleur UniFi : %s → HTTP %d", chemin, resp.StatusCode)
	}
	lim := &io.LimitedReader{R: resp.Body, N: tailleMaxReponse + 1}
	if err := lireData(json.NewDecoder(lim), liste, max, garder); err != nil {
		if lim.N <= 0 {
			return errors.New("contrôleur UniFi : réponse trop grande")
		}
		return fmt.Errorf("contrôleur UniFi : réponse illisible : %w", err)
	}
	return nil
}

// lireData : liste « data » de la réponse, lue élément par élément dans
// liste. Relecture du 21/11 : la réponse entière était lue, copiée puis
// décodée (~4 fois sa taille en mémoire) ; maintenant, un élément à la
// fois, et les champs inutiles ne sont pas gardés. SPEC § 181 (revue du
// 10/12) : au plus max éléments gardés (avant, 16 Mio de « {} » donnaient
// 5,59 millions d'éléments et ~2,9 Gio de tas avant les bornes de Ajouter).
func lireData[T any](dec *json.Decoder, liste *[]T, max int, garder func(T) bool) error {
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return fmt.Errorf("objet attendu (%v)", err)
	}
	for dec.More() {
		cle, err := dec.Token()
		if err != nil {
			return err
		}
		if cle != "data" {
			var autre json.RawMessage // « meta » : petit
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
			continue // « data »: null
		}
		if t != json.Delim('[') {
			return errors.New("« data » : liste attendue")
		}
		// Borne commune à tous les « data » de la réponse (une clé répétée
		// ne la double pas).
		reste := max - len(*liste)
		if err := jsonborne.Elements(dec, reste, func(e T) {
			if garder == nil || garder(e) {
				*liste = append(*liste, e)
			}
		}); err != nil {
			return err
		}
	}
	return nil
}

// Site : un site du contrôleur.
type Site struct {
	Nom  string `json:"name"`
	Desc string `json:"desc"`
}

// Sites : sites du contrôleur.
func (c *Client) Sites(ctx context.Context) ([]Site, error) {
	var s []Site
	return s, lire(ctx, c, "/api/self/sites", &s, maxSites)
}

// LireSite : appareils, clients et santé d'un site (bornés à la lecture).
func (c *Client) LireSite(ctx context.Context, site string) (Donnees, error) {
	var d Donnees
	base := "/api/s/" + url.PathEscape(site)
	if err := lire(ctx, c, base+"/stat/device", &d.Appareils, maxAppareils); err != nil {
		return d, err
	}
	if err := lire(ctx, c, base+"/stat/sta", &d.Clients, maxClients); err != nil {
		return d, err
	}
	return d, lire(ctx, c, base+"/stat/health", &d.Sante, maxSante)
}

// rythmeConnus : clients connus relus au plus toutes les 10 minutes (la
// liste change rarement et peut être longue).
const rythmeConnus = 10 * time.Minute

// connusDe : clients connus du site qui ont un nom saisi dans UniFi (alias),
// connectés ou non (SPEC § 187 : « stat/sta » ne donne que les clients
// connectés ; un appareil hors ligne restait sans nom dans l'IPAM). Liste
// gardée rythmeConnus. Une erreur ne fait pas échouer le relevé : la liste
// précédente reste (vide au début), et la lecture est refaite au relevé
// suivant.
func (c *Client) connusDe(ctx context.Context, site string, maintenant time.Time) []ClientConnu {
	if prec, ok := c.connus[site]; ok && maintenant.Sub(prec.le) < rythmeConnus {
		return prec.liste
	}
	var l []ClientConnu
	err := lireSi(ctx, c, "/api/s/"+url.PathEscape(site)+"/rest/user", &l, maxConnusLus,
		func(u ClientConnu) bool { return u.Nom != "" && u.Mac != "" })
	if err != nil {
		return c.connus[site].liste
	}
	if len(l) > maxConnus {
		l = l[:maxConnus]
	}
	if c.connus == nil {
		c.connus = map[string]cacheConnus{}
	}
	c.connus[site] = cacheConnus{le: maintenant, liste: l}
	return l
}

// --- Données de l'API (champs utiles seulement) ---------------------------------------

// Nombre : nombre JSON, ou texte qui contient un nombre (l'API UniFi mélange).
type Nombre float64

func (n *Nombre) UnmarshalJSON(b []byte) error {
	b = bytes.Trim(b, `"`)
	if len(b) == 0 || string(b) == "null" {
		*n = 0
		return nil
	}
	v, err := strconv.ParseFloat(string(b), 64)
	if err != nil {
		*n = 0     // valeur illisible : ignorée plutôt que tout refuser
		return nil //nolint:nilerr
	}
	*n = Nombre(v)
	return nil
}

// Donnees : un site lu.
type Donnees struct {
	Appareils []Appareil
	Clients   []ClientUniFi
	Sante     []Sous
	Connus    []ClientConnu // clients connus nommés (SPEC § 187)
}

// ClientConnu : client déjà vu par le contrôleur (« rest/user »), connecté
// ou non. Nom : alias saisi dans UniFi (vide s'il n'y en a pas).
type ClientConnu struct {
	Nom string `json:"name"`
	Mac string `json:"mac"`
}

// Appareil : borne, switch, passerelle.
type Appareil struct {
	Nom          string `json:"name"`
	Mac          string `json:"mac"`
	Type         string `json:"type"`
	Modele       string `json:"model"`
	Version      string `json:"version"`
	IP           string `json:"ip"`
	Etat         Nombre `json:"state"`
	Uptime       Nombre `json:"uptime"`
	Upgradable   bool   `json:"upgradable"`
	Stations     Nombre `json:"user-num_sta"`
	Invites      Nombre `json:"guest-num_sta"`
	RxOctets     Nombre `json:"rx_bytes"`
	TxOctets     Nombre `json:"tx_bytes"`
	SystemeStats struct {
		CPU Nombre `json:"cpu"`
		Mem Nombre `json:"mem"`
	} `json:"system-stats"`
	Temperatures        Temperatures `json:"temperatures"`
	TemperatureGenerale Nombre       `json:"general_temperature"`
	Ports               Ports        `json:"port_table"`
	Radios              Radios       `json:"radio_table_stats"`
	// Uplink : où l'appareil est branché (switch parent et son port, ou
	// borne parente en maillage Wi-Fi) ; vue physique (SPEC § 214.6).
	Uplink struct {
		Mac         string `json:"uplink_mac"`
		PortDistant Nombre `json:"uplink_remote_port"`
		Type        string `json:"type"` // wire, wireless
		Vitesse     Nombre `json:"speed"`
	} `json:"uplink"`
}

// Temperature : une sonde de température d'un appareil.
type Temperature struct {
	Nom    string `json:"name"`
	Type   string `json:"type"`
	Valeur Nombre `json:"value"`
}

// Port : un port d'un switch ou d'une passerelle.
type Port struct {
	Numero    Nombre `json:"port_idx"`
	Nom       string `json:"name"`
	Rx        Nombre `json:"rx_bytes"`
	Tx        Nombre `json:"tx_bytes"`
	RxErreurs Nombre `json:"rx_errors"`
	TxErreurs Nombre `json:"tx_errors"`
	RxRejets  Nombre `json:"rx_dropped"`
	TxRejets  Nombre `json:"tx_dropped"`
	Vitesse   Nombre `json:"speed"`
	PoE       Nombre `json:"poe_power"`
	// Vue physique (retour du 13/12) : appareils appris sur le port
	// (passerelle d'un autre fabricant, que le contrôleur ne liste pas
	// parmi ses clients) et agrégation (LAG : numéro du port maître,
	// « false » sinon).
	Macs              MacsPort `json:"mac_table"`
	DerniereConnexion struct {
		Mac string `json:"mac"`
	} `json:"last_connection"`
	AgregePar Nombre `json:"aggregated_by"`
}

// maxMacsPort : adresses gardées par port. Au-delà, le port mène à
// d'autres switchs ou bornes (liaison) : ses adresses ne disent pas où est
// branché un appareil, seul leur nombre est envoyé.
const maxMacsPort = 8

// MacsPort : adresses apprises sur un port (les maxMacsPort premières) et
// leur nombre total ; la liste est lue en flux, rien n'est gardé au-delà.
type MacsPort struct {
	Macs  []string
	Total int
}

// sauter : élément lu puis jeté.
type sauter struct{}

func (*sauter) UnmarshalJSON([]byte) error { return nil }

func (m *MacsPort) UnmarshalJSON(b []byte) error {
	*m = MacsPort{}
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	if t, err := dec.Token(); err != nil || t != json.Delim('[') {
		return nil // forme inattendue : ignorée plutôt que tout refuser
	}
	for dec.More() {
		if len(m.Macs) < maxMacsPort {
			var e struct {
				Mac string `json:"mac"`
			}
			if err := dec.Decode(&e); err != nil {
				return err
			}
			if e.Mac != "" {
				m.Macs = append(m.Macs, e.Mac)
			}
		} else if err := dec.Decode(&sauter{}); err != nil {
			return err
		}
		m.Total++
	}
	_, err := dec.Token()
	return err
}

// Radio : une radio d'une borne.
type Radio struct {
	Nom   string `json:"name"`
	Radio string `json:"radio"`
	CU    Nombre `json:"cu_total"`
}

// Listes d'un appareil, bornées dès le décodage (SPEC § 181, revue du
// 10/12) : un seul appareil de 16 Mio ne remplit plus la mémoire.
type (
	Temperatures []Temperature
	Ports        []Port
	Radios       []Radio
)

func (l *Temperatures) UnmarshalJSON(b []byte) (err error) {
	*l, err = jsonborne.Liste[Temperature](b, maxTemperatures)
	return err
}

func (l *Ports) UnmarshalJSON(b []byte) (err error) {
	*l, err = jsonborne.Liste[Port](b, maxPorts)
	return err
}

func (l *Radios) UnmarshalJSON(b []byte) (err error) {
	*l, err = jsonborne.Liste[Radio](b, maxRadios)
	return err
}

// ClientUniFi : appareil connecté (téléphone, PC…).
type ClientUniFi struct {
	Nom          string `json:"name"`
	NomHote      string `json:"hostname"`
	Mac          string `json:"mac"`
	IP           string `json:"ip"` // adresse actuelle (IPAM, SPEC § 163)
	Filaire      bool   `json:"is_wired"`
	ESSID        string `json:"essid"`
	APMac        string `json:"ap_mac"`
	Radio        string `json:"radio"`
	Signal       Nombre `json:"signal"`
	Satisfaction Nombre `json:"satisfaction"`
	Uptime       Nombre `json:"uptime"`
	Rx           Nombre `json:"rx_bytes"`
	Tx           Nombre `json:"tx_bytes"`
	// Switch et port d'un client filaire (vue physique, SPEC § 214.6).
	SwMac  string `json:"sw_mac"`
	SwPort Nombre `json:"sw_port"`
}

// Sous : santé d'un sous-système (wlan, lan, wan…).
type Sous struct {
	Sous        string `json:"subsystem"`
	Deconnectes Nombre `json:"num_disconnected"`
}
