// SPDX-License-Identifier: GPL-3.0-or-later

// Package diagnostic : « mirador-agent -diagnostic » (et mirador-collector),
// SPEC § 194. Quand une machine n'envoie plus, l'administrateur lance cette
// commande sur la machine : elle teste la route vers mirador-server étape
// par étape et dit, en français, ce qui bloque et quoi faire.
//
// Étapes, dans l'ordre du chemin d'un envoi :
//  1. adresse du serveur (configuration) ;
//  2. proxy (MIRADOR_PROXY, interface ou variables d'environnement) ;
//  3. DNS (nom du serveur, ou du proxy) ;
//  4. TCP (le port répond-il ?) ;
//  5. TLS (certificat reconnu, nom, date de fin) ;
//  6. réponse du serveur au token (accepté, refusé et pourquoi) ;
//  7. heure de la machine comparée à celle du serveur ;
//  8. lots en attente dans le tampon disque.
//
// Lecture seule : une seule requête authentifiée est envoyée, la demande de
// version (GET /api/agent/v1/update), qui ne change rien côté serveur (pas
// de battement, pas de données). Le token n'est jamais affiché. Le
// mot de passe éventuel du proxy est masqué.
//
// Coût : une connexion TCP, une poignée de main TLS et une requête HTTP ;
// lancé à la main seulement, jamais par le service.
package diagnostic

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/version"
)

// Etat d'une étape.
type Etat int

// États possibles d'une étape.
const (
	OK        Etat = iota // tout va bien
	Attention             // marche, mais à surveiller
	Echec                 // bloque l'envoi
	Saute                 // pas testé (étape précédente en échec, ou sans objet)
)

// Etape : résultat d'une vérification.
type Etape struct {
	Nom     string
	Etat    Etat
	Detail  string // ce qui a été vu
	Conseil string // quoi faire ('' : rien)
}

// Options du diagnostic. Les champs vides prennent la valeur de l'agent.
type Options struct {
	Produit       string // « mirador-agent » ou « mirador-collector »
	Serveur       string // https://… ('' : pas de mirador-server, envoi direct)
	URLMetriques  string // utilisée si Serveur est vide
	FichierToken  string
	FichierJeton  string // jeton d'enrôlement (premier démarrage)
	DossierTampon string // tampon disque ('' : pas vérifié)
	Empreinte     string // empreinte de la machine (en-tête, comme le service)
	Capacites     string // en-tête des capacités (comme le service)

	// Transport : proxy et autorités du service (envoi.TransportServeur).
	Transport *http.Transport
	// Resoudre : résolution DNS (nil : celle du système ; remplacée dans
	// les tests).
	Resoudre func(ctx context.Context, hote string) ([]string, error)
	// Maintenant : horloge de la machine (nil : time.Now ; tests).
	Maintenant func() time.Time
	// Delai : délai de chaque étape réseau (0 : 10 s).
	Delai time.Duration
}

// Tolérances d'heure : mêmes valeurs que le serveur
// (ingestion.LimitesHorlogeDefaut).
const (
	toleranceHeure = 30 * time.Second
	maximumHeure   = 10 * time.Minute
	// finProche : certificat qui expire bientôt (attention).
	finProche = 14 * 24 * time.Hour
)

// Lancer fait toutes les étapes, dans l'ordre. Après un échec, les étapes
// réseau suivantes sont sautées (elles échoueraient pour la même raison) ;
// le tampon disque est toujours regardé.
func Lancer(ctx context.Context, o Options) []Etape {
	o.completer()
	d := &diag{o: o}
	d.cible()
	if !d.bloque {
		d.proxy()
	}
	if !d.bloque {
		d.dns()
	}
	if !d.bloque {
		d.tcp()
	}
	if !d.bloque {
		d.tls(ctx)
	}
	if !d.bloque {
		d.serveur(ctx)
	}
	if !d.bloque && d.dateServeur != (time.Time{}) {
		d.heure()
	}
	d.tampon()
	return d.etapes
}

func (o *Options) completer() {
	if o.Produit == "" {
		o.Produit = "mirador-agent"
	}
	if o.Transport == nil {
		o.Transport = &http.Transport{Proxy: http.ProxyFromEnvironment}
	}
	if o.Resoudre == nil {
		o.Resoudre = net.DefaultResolver.LookupHost
	}
	if o.Maintenant == nil {
		o.Maintenant = time.Now
	}
	if o.Delai <= 0 {
		o.Delai = 10 * time.Second
	}
}

// diag : état pendant le diagnostic.
type diag struct {
	o      Options
	etapes []Etape
	bloque bool // un échec réseau : la suite est sautée

	u           *url.URL // adresse testée
	proxyURL    *url.URL // proxy utilisé (nil : direct)
	adresses    []string // adresses du nom (serveur ou proxy)
	jointe      string   // celle qui a répondu à l'étape TCP
	dateServeur time.Time
	milieu      time.Time // heure locale au milieu de la requête
	tlsVu       bool      // certificat déjà vérifié à l'étape TLS
}

func (d *diag) ajouter(e Etape) {
	d.etapes = append(d.etapes, e)
	if e.Etat == Echec {
		d.bloque = true
	}
}

// --- 1. Adresse -----------------------------------------------------------------

func (d *diag) cible() {
	brute := d.o.Serveur
	quoi := "mirador-server"
	if brute == "" {
		brute, quoi = d.o.URLMetriques, "destination des métriques"
	}
	u, err := url.Parse(brute)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		d.ajouter(Etape{Nom: "Adresse", Etat: Echec, Detail: "adresse illisible : « " + brute + " »",
			Conseil: "corriger MIRADOR_SERVEUR dans la configuration (forme https://nom.exemple.fr)"})
		return
	}
	d.u = u
	detail := quoi + " : " + u.Scheme + "://" + u.Host
	if u.Scheme == "http" {
		d.ajouter(Etape{Nom: "Adresse", Etat: Attention, Detail: detail + " (sans chiffrement)",
			Conseil: "utiliser https:// : le token passe en clair sur le réseau"})
		return
	}
	d.ajouter(Etape{Nom: "Adresse", Etat: OK, Detail: detail})
}

// port : port de l'adresse testée (443 par défaut).
func port(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if u.Scheme == "http" {
		return "80"
	}
	return "443"
}

// --- 2. Proxy -------------------------------------------------------------------

func (d *diag) proxy() {
	if d.o.Transport.Proxy == nil {
		d.ajouter(Etape{Nom: "Proxy", Etat: OK, Detail: "aucun : connexion directe"})
		return
	}
	req := &http.Request{Method: http.MethodGet, URL: d.u, Header: http.Header{}}
	p, err := d.o.Transport.Proxy(req)
	switch {
	case err != nil:
		d.ajouter(Etape{Nom: "Proxy", Etat: Echec, Detail: "réglage du proxy illisible : " + nettoyer(err.Error()),
			Conseil: "corriger MIRADOR_PROXY (forme http://proxy:3128) ou HTTPS_PROXY"})
	case p == nil:
		d.ajouter(Etape{Nom: "Proxy", Etat: OK, Detail: "aucun : connexion directe"})
	default:
		d.proxyURL = p
		d.ajouter(Etape{Nom: "Proxy", Etat: OK, Detail: "par " + p.Redacted()})
	}
}

// hoteJoint : nom et port joints en TCP (le proxy s'il y en a un).
func (d *diag) hoteJoint() (string, string) {
	if d.proxyURL != nil {
		p := d.proxyURL.Port()
		if p == "" {
			p = map[string]string{"https": "443", "socks5": "1080"}[d.proxyURL.Scheme]
			if p == "" {
				p = "80"
			}
		}
		return d.proxyURL.Hostname(), p
	}
	return d.u.Hostname(), port(d.u)
}

// --- 3. DNS ---------------------------------------------------------------------

func (d *diag) dns() {
	hote, _ := d.hoteJoint()
	quoi := "le serveur"
	if d.proxyURL != nil {
		quoi = "le proxy"
	}
	if net.ParseIP(hote) != nil {
		d.adresses = []string{hote}
		d.ajouter(Etape{Nom: "DNS", Etat: Saute, Detail: "adresse IP donnée pour " + quoi + " : pas de nom à résoudre"})
		return
	}
	ctx, annuler := context.WithTimeout(context.Background(), d.o.Delai)
	defer annuler()
	debut := time.Now()
	adr, err := d.o.Resoudre(ctx, hote)
	if err != nil || len(adr) == 0 {
		detail := hote + " : nom inconnu"
		var de *net.DNSError
		if errors.As(err, &de) && (de.IsTimeout || de.IsTemporary) {
			detail = hote + " : le serveur DNS ne répond pas"
		}
		d.ajouter(Etape{Nom: "DNS", Etat: Echec, Detail: detail,
			Conseil: "vérifier le DNS de la machine (/etc/resolv.conf, ou les réglages réseau sous Windows) et l'orthographe du nom"})
		return
	}
	d.adresses = adr
	d.ajouter(Etape{Nom: "DNS", Etat: OK, Detail: hote + " → " + strings.Join(premiers(adr, 3), ", ") + duree(time.Since(debut))})
}

func premiers(l []string, n int) []string {
	if len(l) > n {
		return append(l[:n:n], "…")
	}
	return l
}

// --- 4. TCP ---------------------------------------------------------------------

func (d *diag) tcp() {
	hote, p := d.hoteJoint()
	var derniere error
	for _, a := range d.adresses {
		debut := time.Now()
		c, err := net.DialTimeout("tcp", net.JoinHostPort(a, p), d.o.Delai)
		if err == nil {
			_ = c.Close()
			d.jointe = a
			d.ajouter(Etape{Nom: "TCP", Etat: OK, Detail: net.JoinHostPort(a, p) + " répond" + duree(time.Since(debut))})
			return
		}
		derniere = err
	}
	e := Etape{Nom: "TCP", Etat: Echec, Detail: net.JoinHostPort(hote, p) + " : " + causeTCP(derniere)}
	switch {
	case refusee(derniere):
		e.Conseil = "rien n'écoute sur ce port : vérifier que le reverse proxy (ou mirador-server) tourne et le port dans l'adresse"
	case delaiDepasse(derniere):
		e.Conseil = "un pare-feu bloque probablement la sortie (ou l'entrée du serveur) : autoriser TCP " + p + " vers " + hote
	default:
		e.Conseil = "vérifier la route vers " + hote + " (passerelle, VPN, pare-feu)"
	}
	d.ajouter(e)
}

func causeTCP(err error) string {
	switch {
	case err == nil:
		return "aucune adresse"
	case refusee(err):
		return "connexion refusée"
	case delaiDepasse(err):
		return "pas de réponse (délai dépassé)"
	case errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH):
		return "réseau injoignable"
	}
	return nettoyer(err.Error())
}

// refusee : connexion refusée (rien n'écoute). Sous Windows, l'erreur
// (WSAECONNREFUSED) n'est pas syscall.ECONNREFUSED : on lit son texte.
func refusee(err error) bool {
	return err != nil && (errors.Is(err, syscall.ECONNREFUSED) || strings.Contains(err.Error(), "refused"))
}

func delaiDepasse(err error) bool {
	var ne net.Error
	return errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout())
}

// --- 5. TLS ---------------------------------------------------------------------

func (d *diag) tls(ctx context.Context) {
	if d.u.Scheme != "https" {
		d.ajouter(Etape{Nom: "TLS", Etat: Saute, Detail: "adresse en http:// : pas de chiffrement"})
		return
	}
	if d.proxyURL != nil {
		// Le TLS passe dans le tunnel du proxy : vérifié avec la requête.
		d.ajouter(Etape{Nom: "TLS", Etat: Saute, Detail: "vérifié à travers le proxy à l'étape suivante"})
		return
	}
	cfg := d.configTLS()
	dialer := &net.Dialer{Timeout: d.o.Delai}
	ctx, annuler := context.WithTimeout(ctx, d.o.Delai)
	defer annuler()
	debut := time.Now()
	c, err := (&tls.Dialer{NetDialer: dialer, Config: cfg}).DialContext(ctx, "tcp", net.JoinHostPort(d.jointe, port(d.u)))
	if err != nil {
		d.ajouter(etapeErreurTLS(err, d.u.Hostname()))
		return
	}
	defer c.Close()
	etat := c.(*tls.Conn).ConnectionState()
	d.tlsVu = true
	d.ajouter(etapeCertificat(etat, d.o.Maintenant(), duree(time.Since(debut))))
}

func (d *diag) configTLS() *tls.Config {
	var cfg *tls.Config
	if d.o.Transport.TLSClientConfig != nil {
		cfg = d.o.Transport.TLSClientConfig.Clone()
	} else {
		cfg = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	cfg.ServerName = d.u.Hostname()
	return cfg
}

// etapeCertificat : certificat accepté ; attention s'il expire bientôt.
func etapeCertificat(etat tls.ConnectionState, maintenant time.Time, temps string) Etape {
	e := Etape{Nom: "TLS", Etat: OK, Detail: tls.VersionName(etat.Version) + temps}
	if len(etat.PeerCertificates) == 0 {
		return e
	}
	c := etat.PeerCertificates[0]
	emetteur := c.Issuer.CommonName
	if emetteur == "" && len(c.Issuer.Organization) > 0 {
		emetteur = c.Issuer.Organization[0]
	}
	e.Detail += ", certificat reconnu (émis par " + nettoyer(emetteur) + ", valable jusqu'au " + c.NotAfter.Local().Format("02/01/2006") + ")"
	if reste := c.NotAfter.Sub(maintenant); reste < finProche {
		e.Etat = Attention
		e.Conseil = fmt.Sprintf("le certificat du serveur expire dans %d jour(s) : vérifier son renouvellement", int(reste.Hours()/24))
	}
	return e
}

// etapeErreurTLS : explique un refus de la poignée de main.
func etapeErreurTLS(err error, hote string) Etape {
	e := Etape{Nom: "TLS", Etat: Echec}
	var inconnue x509.UnknownAuthorityError
	var nom x509.HostnameError
	var invalide x509.CertificateInvalidError
	var verif *tls.CertificateVerificationError
	switch {
	case errors.As(err, &inconnue):
		e.Detail = "certificat émis par une autorité inconnue de cette machine"
		if inconnue.Cert != nil {
			e.Detail += " (« " + nettoyer(inconnue.Cert.Issuer.CommonName) + " »)"
		}
		e.Conseil = "autorité interne : donner son certificat (PEM) dans MIRADOR_CA ; sinon, magasin de certificats du système pas à jour, ou un proxy filtrant déchiffre le trafic"
	case errors.As(err, &nom):
		e.Detail = "le certificat ne porte pas le nom « " + hote + " »"
		if nom.Certificate != nil && len(nom.Certificate.DNSNames) > 0 {
			e.Detail += " (il porte : " + nettoyer(strings.Join(premiers(nom.Certificate.DNSNames, 4), ", ")) + ")"
		}
		e.Conseil = "utiliser dans MIRADOR_SERVEUR un nom présent dans le certificat, ou refaire le certificat du serveur avec ce nom"
	case errors.As(err, &invalide) && invalide.Reason == x509.Expired:
		e.Detail = "certificat expiré ou pas encore valable"
		e.Conseil = "renouveler le certificat du serveur ; si le certificat est bon, vérifier l'heure de cette machine"
	case errors.As(err, &verif):
		e.Detail = "certificat refusé : " + nettoyer(verif.Err.Error())
		e.Conseil = "vérifier le certificat du serveur (chaîne complète, autorité)"
	case delaiDepasse(err):
		e.Detail = "pas de réponse à la poignée de main TLS"
		e.Conseil = "le port répond mais ne parle pas TLS : mauvais port, ou un équipement filtre le trafic"
	default:
		e.Detail = "poignée de main impossible : " + nettoyer(err.Error())
		e.Conseil = "vérifier que l'adresse mène bien au reverse proxy HTTPS de Mirador"
	}
	return e
}

// --- 6. Serveur et token -----------------------------------------------------------

func (d *diag) serveur(ctx context.Context) {
	if d.o.Serveur == "" {
		d.ajouter(Etape{Nom: "Token", Etat: Saute, Detail: "pas de mirador-server (envoi direct vers la destination des métriques)"})
		return
	}
	token, err := config.LireToken(d.o.FichierToken)
	if err != nil {
		if _, errJ := os.Stat(d.o.FichierJeton); d.o.FichierJeton != "" && errJ == nil {
			d.ajouter(Etape{Nom: "Token", Etat: Attention, Detail: "pas encore de token : enrôlement en attente (jeton présent)",
				Conseil: "démarrer le service, puis approuver la machine dans Mirador (Machines)"})
			return
		}
		e := Etape{Nom: "Token", Etat: Echec, Detail: nettoyer(err.Error()),
			Conseil: "ré-enrôler la machine (commande d'installation de Mirador, page Machines › Ajouter)"}
		if errors.Is(err, fs.ErrPermission) {
			e.Conseil = "lancer le diagnostic avec sudo (ou en administrateur) : le token n'est lisible que par le service"
		}
		d.ajouter(e)
		return
	}
	ctx, annuler := context.WithTimeout(ctx, d.o.Delai)
	defer annuler()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(d.o.Serveur, "/")+protocole.CheminMaj, nil)
	if err != nil {
		d.ajouter(Etape{Nom: "Serveur", Etat: Echec, Detail: nettoyer(err.Error())})
		return
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set(protocole.EnteteProtocole, "1")
	req.Header.Set(protocole.EnteteVersion, version.Version)
	req.Header.Set(protocole.EnteteHeure, fmt.Sprint(d.o.Maintenant().UnixMilli()))
	if d.o.Capacites != "" {
		req.Header.Set(protocole.EnteteCapacites, d.o.Capacites)
	}
	if d.o.Empreinte != "" {
		req.Header.Set(protocole.EnteteEmpreinte, d.o.Empreinte)
	}
	req.Header.Set("User-Agent", d.o.Produit+"/"+version.Version+" (diagnostic)")
	client := &http.Client{Transport: d.o.Transport, Timeout: d.o.Delai,
		// Une redirection perdrait le token (ou l'enverrait ailleurs) : refusée.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	debut := time.Now()
	resp, err := client.Do(req)
	fin := time.Now()
	if err != nil {
		if d.proxyURL != nil {
			d.ajouter(erreurParProxy(err, d.u.Hostname(), port(d.u)))
		} else {
			d.ajouter(Etape{Nom: "Serveur", Etat: Echec, Detail: "pas de réponse : " + nettoyer(err.Error()),
				Conseil: "vérifier le reverse proxy devant mirador-server"})
		}
		return
	}
	defer resp.Body.Close()
	brut, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	if t, err := http.ParseTime(resp.Header.Get("Date")); err == nil {
		d.dateServeur, d.milieu = t, d.o.Maintenant().Add(-fin.Sub(debut)/2)
	}
	if d.proxyURL != nil && resp.TLS != nil && !d.tlsVu {
		e := etapeCertificat(*resp.TLS, d.o.Maintenant(), "")
		e.Detail += " (à travers le proxy)"
		d.ajouter(e)
	}
	d.ajouter(etapeReponse(resp.StatusCode, premiereLigne(brut), duree(fin.Sub(debut))))
}

// textes503 : réponses 503 de mirador-server aux agents. Tout autre texte
// (page d'erreur) vient du reverse proxy : mirador-server ne répond pas.
var textes503 = []string{"base indisponible", "stockage indisponible", "configuration indisponible",
	"serveur occupé", "serveur en cours d'arrêt", "trop de requêtes en cours", "téléchargement déjà en cours"}

func deMirador(texte string) bool {
	for _, t := range textes503 {
		if strings.Contains(texte, t) {
			return true
		}
	}
	return false
}

// etapeReponse : lit la réponse du serveur à la demande authentifiée.
func etapeReponse(code int, texte, temps string) Etape {
	e := Etape{Nom: "Token"}
	switch {
	case code == http.StatusOK:
		e.Etat, e.Detail = OK, "accepté par mirador-server"+temps
	case code == http.StatusUnauthorized && strings.Contains(texte, "token refusé"):
		e.Etat, e.Detail = Echec, "refusé par mirador-server (token inconnu ou révoqué, ou machine pas encore approuvée)"
		e.Conseil = "regarder la machine dans Mirador (Machines) : approuvée ? sinon, ré-enrôler avec la commande d'installation"
	case code == http.StatusForbidden && strings.Contains(texte, "adresse non autorisée"):
		e.Etat, e.Detail = Echec, "refusé : la machine envoie depuis une adresse non autorisée pour ce token"
		e.Conseil = "fiche de la machine dans Mirador : autoriser la nouvelle adresse (bouton proposé), ou corriger l'adresse de sortie (NAT, tunnel)"
	case code == http.StatusForbidden && strings.Contains(texte, "autre machine"):
		e.Etat, e.Detail = Echec, "refusé : ce token est lié à une autre machine (copie du token, ou machine réinstallée)"
		e.Conseil = "fiche de la machine dans Mirador : délier le token de l'ancienne machine, ou ré-enrôler celle-ci"
	case code == http.StatusTooManyRequests:
		e.Etat, e.Detail = Attention, "le serveur limite cette adresse : « "+texte+" »"
		e.Conseil = "attendre quelques minutes ; si cela dure, trop d'échecs viennent de cette adresse (autres agents mal réglés derrière le même NAT ?)"
	case code == http.StatusServiceUnavailable && deMirador(texte):
		e.Etat, e.Detail = Attention, "serveur occupé ou en maintenance : « "+texte+" »"
		e.Conseil = "réessayer dans une minute ; les données attendent dans le tampon"
	case code == http.StatusNotFound || code == http.StatusMethodNotAllowed:
		e.Etat, e.Detail = Echec, fmt.Sprintf("HTTP %d : l'adresse ne mène pas à mirador-server", code)
		e.Conseil = "vérifier le reverse proxy : /api/agent/ doit être transmis à mirador-server"
	case code == http.StatusBadGateway || code == http.StatusGatewayTimeout || code == http.StatusServiceUnavailable:
		e.Etat, e.Detail = Echec, fmt.Sprintf("HTTP %d : le reverse proxy répond, mais pas mirador-server derrière", code)
		e.Conseil = "vérifier que mirador-server tourne (systemctl status mirador-server) et l'adresse dans le reverse proxy"
	case code >= 300 && code < 400:
		e.Etat, e.Detail = Echec, fmt.Sprintf("HTTP %d : redirection (non suivie, elle ferait perdre le token)", code)
		e.Conseil = "mettre dans MIRADOR_SERVEUR l'adresse finale (https://, bon nom), sans redirection"
	case code == http.StatusUnauthorized || code == http.StatusForbidden || code == http.StatusProxyAuthRequired:
		e.Etat, e.Detail = Echec, fmt.Sprintf("HTTP %d sans le message de Mirador : refusé avant mirador-server", code)
		e.Conseil = "un équipement devant Mirador (reverse proxy, tunnel, pare-feu applicatif) bloque l'agent : autoriser /api/agent/ sans authentification"
	default:
		e.Etat, e.Detail = Echec, fmt.Sprintf("réponse inattendue HTTP %d", code)
		if texte != "" {
			e.Detail += " : « " + texte + " »"
		}
		e.Conseil = "vérifier le reverse proxy et le journal de mirador-server"
	}
	return e
}

// erreurParProxy : la requête n'aboutit pas à travers le proxy.
func erreurParProxy(err error, hote, port string) Etape {
	m := err.Error()
	e := Etape{Nom: "Proxy", Etat: Echec, Detail: "le proxy n'ouvre pas la connexion vers " + hote + " : " + nettoyer(m),
		Conseil: "autoriser " + hote + ":" + port + " sur le proxy (CONNECT), ou vérifier son identifiant"}
	if strings.Contains(m, "certificate") || strings.Contains(m, "x509") {
		return etapeErreurTLS(err, hote)
	}
	return e
}

// --- 7. Heure -------------------------------------------------------------------

func (d *diag) heure() {
	ecart := d.milieu.Sub(d.dateServeur)
	a := ecart
	if a < 0 {
		a = -a
	}
	sens := "en avance"
	if ecart < 0 {
		sens = "en retard"
	}
	texte := "machine " + sens + " de " + a.Round(time.Second).String() + " sur le serveur"
	conseil := "régler la synchronisation de l'heure (NTP : timedatectl status, ou w32tm /query /status sous Windows)"
	switch {
	case a <= toleranceHeure:
		d.ajouter(Etape{Nom: "Heure", Etat: OK, Detail: "à l'heure (écart de moins de 30 s)"})
	case a <= maximumHeure:
		d.ajouter(Etape{Nom: "Heure", Etat: Attention, Detail: texte + " : corrigé par le serveur", Conseil: conseil})
	default:
		d.ajouter(Etape{Nom: "Heure", Etat: Echec, Detail: texte + " : données refusées par le serveur (plus de 10 min)", Conseil: conseil})
	}
}

// --- 8. Tampon disque ------------------------------------------------------------

func (d *diag) tampon() {
	if d.o.DossierTampon == "" {
		return
	}
	n, taille, ancien, err := lireTampon(d.o.DossierTampon)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		d.etapes = append(d.etapes, Etape{Nom: "Tampon", Etat: OK, Detail: "vide (rien en attente)"})
	case errors.Is(err, fs.ErrPermission):
		d.etapes = append(d.etapes, Etape{Nom: "Tampon", Etat: Saute, Detail: d.o.DossierTampon + " illisible",
			Conseil: "lancer le diagnostic avec sudo pour voir les lots en attente"})
	case err != nil:
		d.etapes = append(d.etapes, Etape{Nom: "Tampon", Etat: Attention, Detail: nettoyer(err.Error())})
	case n == 0:
		d.etapes = append(d.etapes, Etape{Nom: "Tampon", Etat: OK, Detail: "vide (rien en attente)"})
	default:
		d.etapes = append(d.etapes, Etape{Nom: "Tampon", Etat: Attention,
			Detail:  fmt.Sprintf("%d lot(s) en attente (%s), le plus ancien du %s", n, octets(taille), ancien.Local().Format("02/01 15:04")),
			Conseil: "ils partiront d'eux-mêmes dès que l'envoi remarche (les plus vieux que 24 h sont jetés)"})
	}
}

// lireTampon compte les lots (*.lot) du dossier et de ses sous-dossiers
// directs (le collecteur a un tampon pour le syslog).
func lireTampon(dossier string) (n int, taille int64, ancien time.Time, err error) {
	if _, err = os.Stat(dossier); err != nil {
		return 0, 0, ancien, err
	}
	for _, motif := range []string{"*.lot", "*/*.lot"} {
		noms, errG := filepath.Glob(filepath.Join(dossier, motif))
		if errG != nil {
			return 0, 0, ancien, errG
		}
		for _, nom := range noms {
			info, errS := os.Stat(nom)
			if errS != nil {
				continue // envoyé entre-temps
			}
			n++
			taille += info.Size()
			if ancien.IsZero() || info.ModTime().Before(ancien) {
				ancien = info.ModTime()
			}
		}
	}
	// Dossier illisible : Glob ne le dit pas ; on le vérifie.
	if n == 0 {
		f, errO := os.Open(dossier) // #nosec G304 -- dossier issu de la configuration validée
		if errO != nil {
			return 0, 0, ancien, errO
		}
		_ = f.Close()
	}
	return n, taille, ancien, nil
}

// --- Affichage ------------------------------------------------------------------

// Ecrire affiche les étapes et le verdict ; renvoie le code de sortie
// (0 : rien ne bloque, 1 : un échec).
func Ecrire(w io.Writer, produit string, etapes []Etape) int {
	fmt.Fprintf(w, "Diagnostic %s %s\n\n", produit, version.Version)
	largeur := 0
	for _, e := range etapes {
		largeur = max(largeur, len([]rune(e.Nom)))
	}
	var premier *Etape
	attentions := 0
	for i, e := range etapes {
		fmt.Fprintf(w, "%-12s %-*s  %s\n", "["+marque(e.Etat)+"]", largeur, e.Nom, e.Detail)
		if e.Conseil != "" && e.Etat != OK {
			fmt.Fprintf(w, "%-12s %-*s  → %s\n", "", largeur, "", e.Conseil)
		}
		if e.Etat == Echec && premier == nil {
			premier = &etapes[i]
		}
		if e.Etat == Attention {
			attentions++
		}
	}
	fmt.Fprintln(w)
	switch {
	case premier != nil:
		fmt.Fprintf(w, "Verdict : l'envoi est bloqué à l'étape « %s ».\n", premier.Nom)
		if premier.Conseil != "" {
			fmt.Fprintf(w, "À faire : %s.\n", premier.Conseil)
		}
		return 1
	case attentions > 0:
		fmt.Fprintln(w, "Verdict : l'envoi passe, avec des points à surveiller (ci-dessus).")
	default:
		fmt.Fprintln(w, "Verdict : tout est bon, la machine peut envoyer à Mirador.")
	}
	return 0
}

func marque(e Etat) string {
	switch e {
	case OK:
		return "OK"
	case Attention:
		return "ATTENTION"
	case Echec:
		return "ÉCHEC"
	}
	return "-"
}

// --- Petits outils -----------------------------------------------------------------

func duree(d time.Duration) string {
	if d < time.Millisecond {
		return ""
	}
	return " (" + d.Round(time.Millisecond).String() + ")"
}

func octets(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f Mo", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d Ko", n>>10)
	}
	return fmt.Sprintf("%d octets", n)
}

// premiereLigne : début de la réponse du serveur, en texte affichable.
func premiereLigne(b []byte) string {
	s, _, _ := strings.Cut(string(b), "\n")
	return nettoyer(s)
}

// nettoyer : texte venu du réseau ou d'une erreur, sans caractères de
// contrôle (pas d'échappement de terminal), 160 caractères au plus.
func nettoyer(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > 160 {
		s = string(r[:160]) + "…"
	}
	return s
}
