// SPDX-License-Identifier: GPL-3.0-or-later

// Package sondes : essais de services (SPEC § 48, idée reprise de New Relic
// « synthetics », idée seulement) : HTTP(S), port TCP, ping, DNS. Faits par
// le collecteur (services du LAN) ou par le serveur (vue de l'extérieur),
// avec le même code. Un essai ne fait que lire : requête GET, ouverture de
// connexion, écho ICMP, question DNS.
package sondes

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"mirador-stack/internal/adresses"
	"mirador-stack/internal/durees"
	"mirador-stack/internal/gardien"
	"mirador-stack/internal/motif"
	"mirador-stack/internal/protocole"
)

// Types.
const (
	HTTP = "http"
	TCP  = "tcp"
	Ping = "ping"
	DNS  = "dns"
)

// Bornes.
const (
	// MaxSondes : 1 000 depuis le 12/12 (50 avant). Charge tenue par
	// l'étalement des départs et EssaisSimultanes (voir Tourner).
	MaxSondes        = 1000
	EssaisSimultanes = 64 // essais en cours en même temps, par processus
	etalementMax     = time.Minute
	IntervalleMin    = 30 * time.Second
	IntervalleMax    = time.Hour
	IntervalleDefaut = time.Minute
	Delai            = 10 * time.Second // délai d'un essai
	LenteDefaut      = time.Second
	tailleMaxCorps   = 1 << 20 // corps lu au plus pour chercher le contenu attendu
	// tailleMaxJSON : réponse décodée au plus pour lire un champ JSON
	// (SPEC § 181, revue du 10/12) : décodée en entier, 1 Mio de JSON
	// allouait ~59 Mio ; 64 Kio suffisent à une page d'état.
	tailleMaxJSON    = 64 << 10
	tailleMaxContenu = 200
	tailleMaxCible   = 500
	redirectionsMax  = 3
	ServeurLocal     = "serveur" // « Faite depuis » : le serveur mirador
)

// Sonde : réglage d'un essai.
type Sonde struct {
	Nom        string `json:"nom"`                  // nom affiché, unique
	Type       string `json:"type"`                 // http, tcp, ping, dns
	Cible      string `json:"cible"`                // URL, hôte:port, hôte, serveur DNS (hôte[:port])
	Depuis     string `json:"depuis"`               // « serveur » ou nom du collecteur
	Intervalle string `json:"intervalle,omitempty"` // « 60s » par défaut
	Lente      string `json:"lente,omitempty"`      // au-delà : « lente » (1s par défaut)
	Code       int    `json:"code,omitempty"`       // HTTP : code attendu (0 = 200 à 399)
	Contenu    string `json:"contenu,omitempty"`    // HTTP : texte attendu dans la page
	// ContenuInterdit (HTTP, retour du 19/12, SPEC § 244) : texte qui ne
	// doit pas être dans la page (« maintenance », « error »…). Envoyé
	// seulement aux collecteurs qui le connaissent (CapaciteSondesInterdit).
	ContenuInterdit string `json:"contenu_interdit,omitempty"`
	NonVerifie      bool   `json:"non_verifie,omitempty"` // HTTP : certificat non vérifié (LAN fait maison)
	// HTTP, réponse JSON (SPEC § 81, idée reprise de Checkmate) : champ à
	// lire (« status », « checks.db.status », « items.0.etat ») et valeur
	// attendue (vide : le champ doit seulement exister).
	ChampJSON  string `json:"champ_json,omitempty"`
	ValeurJSON string `json:"valeur_json,omitempty"`
	// Certificat : alerter N jours avant l'expiration du certificat du site
	// (0 = non ; HTTPS seulement).
	Certificat int    `json:"certificat,omitempty"`
	Question   string `json:"question,omitempty"` // DNS : nom demandé
	// Machine sondée (SPEC § 60) : rangement seulement (page de la
	// machine, incidents). Jamais envoyé au collecteur.
	Machine string `json:"machine,omitempty"`
	// Pause (retour du 19/12, SPEC § 244) : sonde gardée mais pas faite
	// (travaux). Jamais envoyée au collecteur : le serveur ne lui passe que
	// les sondes actives.
	Pause bool `json:"pause,omitempty"`
}

// reChampJSON : chemin simple, vide permis.
var reChampJSON = regexp.MustCompile(`^([^.\s]+(\.[^.\s]+)*)?$`)

// Le deux-points est permis pour nommer un ping d'adresse IPv6 (« nas ping
// 2001:db8::1 », SPEC § 62).
var reNom = motif.Doit(`^[\pL\pN][\pL\pN _.:()'-]*$`, 1, 48)

// Durees : intervalle et seuil « lente » effectifs.
func (s *Sonde) Durees() (intervalle, lente time.Duration) {
	intervalle, lente = IntervalleDefaut, LenteDefaut
	if d, err := time.ParseDuration(s.Intervalle); err == nil && d > 0 {
		intervalle = d
	}
	if d, err := time.ParseDuration(s.Lente); err == nil && d > 0 {
		lente = d
	}
	return
}

// Valider : contrôle d'un réglage (nom, type, cible, bornes).
func (s *Sonde) Valider() error {
	var errs []error
	if !reNom.MatchString(s.Nom) {
		errs = append(errs, fmt.Errorf("nom %q invalide (48 caractères au plus : lettres, chiffres, espace, . : _ - ( ) ')", s.Nom))
	}
	if s.Depuis == "" {
		errs = append(errs, errors.New("« faite depuis » manquant"))
	}
	if len(s.Cible) == 0 || len(s.Cible) > tailleMaxCible || strings.ContainsAny(s.Cible, " \t\r\n") {
		errs = append(errs, errors.New("cible vide, trop longue ou avec des espaces"))
	}
	switch s.Type {
	case HTTP:
		if !strings.HasPrefix(s.Cible, "http://") && !strings.HasPrefix(s.Cible, "https://") {
			errs = append(errs, errors.New("HTTP : adresse en http:// ou https:// attendue"))
		}
		if s.Code != 0 && (s.Code < 100 || s.Code > 599) {
			errs = append(errs, errors.New("code attendu entre 100 et 599"))
		}
	case TCP:
		if _, p, err := net.SplitHostPort(s.Cible); err != nil || p == "" {
			errs = append(errs, errors.New("TCP : hôte:port attendu"))
		}
	case Ping:
		if strings.Contains(s.Cible, "/") || strings.Contains(s.Cible, ":") && net.ParseIP(s.Cible) == nil {
			errs = append(errs, errors.New("ping : hôte ou adresse IP attendu"))
		}
	case DNS:
		if s.Question == "" || len(s.Question) > 253 || strings.ContainsAny(s.Question, " /") {
			errs = append(errs, errors.New("DNS : nom à demander attendu"))
		}
	default:
		errs = append(errs, fmt.Errorf("type %q inconnu (http, tcp, ping, dns)", s.Type))
	}
	if len(s.Machine) > 64 || strings.ContainsAny(s.Machine, "\x00\r\n") {
		errs = append(errs, errors.New("nom de machine invalide"))
	}
	if s.Type != HTTP && (s.ChampJSON != "" || s.ValeurJSON != "" || s.Certificat != 0 || s.ContenuInterdit != "") {
		errs = append(errs, errors.New("champ JSON, texte interdit et certificat : sondes HTTP seulement"))
	}
	if s.ChampJSON == "" && s.ValeurJSON != "" {
		errs = append(errs, errors.New("valeur JSON attendue sans champ"))
	}
	if len(s.ChampJSON) > 100 || !reChampJSON.MatchString(s.ChampJSON) {
		errs = append(errs, errors.New("champ JSON : noms séparés par des points (ex. checks.db.status), 100 caractères au plus"))
	}
	if len(s.ValeurJSON) > tailleMaxContenu {
		errs = append(errs, errors.New("valeur JSON attendue trop longue (200 caractères au plus)"))
	}
	if s.Certificat < 0 || s.Certificat > 90 {
		errs = append(errs, errors.New("alerte certificat : 1 à 90 jours avant l'expiration"))
	}
	if s.Certificat > 0 && !strings.HasPrefix(strings.ToLower(s.Cible), "https://") {
		errs = append(errs, errors.New("alerte certificat : adresse en https:// attendue"))
	}
	if len(s.Contenu) > tailleMaxContenu {
		errs = append(errs, errors.New("contenu attendu trop long (200 caractères au plus)"))
	}
	if len(s.ContenuInterdit) > tailleMaxContenu {
		errs = append(errs, errors.New("texte interdit trop long (200 caractères au plus)"))
	}
	for _, d := range []struct{ nom, v string }{{"intervalle", s.Intervalle}, {"lente", s.Lente}} {
		if d.v == "" {
			continue
		}
		if _, err := time.ParseDuration(d.v); err != nil {
			errs = append(errs, fmt.Errorf("%s %q illisible (ex. 60s, 2m)", d.nom, d.v))
		}
	}
	if iv, _ := s.Durees(); iv < IntervalleMin || iv > IntervalleMax {
		errs = append(errs, fmt.Errorf("intervalle hors bornes (%s à %s)", IntervalleMin, IntervalleMax))
	}
	if _, l := s.Durees(); l > Delai {
		errs = append(errs, fmt.Errorf("seuil « lente » au plus %s (délai d'un essai)", Delai))
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("sonde %s : %w", s.Nom, err)
	}
	return nil
}

// Resultat : un essai.
type Resultat struct {
	OK     bool
	Duree  time.Duration
	Code   int    // HTTP
	Erreur string // pourquoi l'essai a échoué (court, pour la page et le message)
	// FinCertificat : fin de validité du certificat du site (HTTPS).
	FinCertificat time.Time
	// Ping (SPEC § 244) : échos envoyés et reçus (0 envoyé : pas un ping).
	Ping MesurePing
	// EchecsSuite : essais ratés de suite, celui-ci compris (0 s'il a
	// réussi). Posé par Tourner ; sert à l'alerte SondeEnEchec (deux de
	// suite, quel que soit le rythme de la sonde, SPEC § 244).
	EchecsSuite int
	// Rapproche : essai fait plus tôt que le rythme, pour confirmer un échec
	// (SPEC § 523). Posé par Tourner. Raté, il ne compte pas dans la
	// disponibilité : une courte panne d'une sonde lente pèserait trois fois.
	Rapproche bool
	// Retour : réussi après au moins deux échecs de suite. Posé par Tourner ;
	// l'alerte en cours se ferme : le résultat part sans attendre.
	Retour bool
	// TLSAncien : le site accepte encore TLS 1.0 ou 1.1 (SPEC § 370) ; nil :
	// pas essayé, ou sans réponse. Posé par Tourner, une fois par jour.
	TLSAncien *bool
	// HSTS : le site dit aux navigateurs de rester en HTTPS (SPEC § 374) ;
	// nil : pas un site HTTPS, ou sans réponse.
	HSTS *bool
	// PostQuantique : échange de clés résistant à un ordinateur quantique (SPEC
	// § 575) ; nil : pas un site HTTPS, ou sans réponse.
	PostQuantique *bool
	// AutoriteP256 : une autorité publique du certificat a une clé P-256, que
	// Chrome refusera (SPEC § 607).
	AutoriteP256 bool
}

// Options : limites de l'exécutant (le serveur refuse les adresses locales).
type Options struct {
	// Refuser : adresse interdite (vrai = refusée), vérifiée à chaque
	// connexion, après résolution du nom, redirections comprises. Serveur :
	// adresses.InterditeServeur ; collecteur : adresses.LocaleOuLienLocal.
	// nil : tout est permis.
	Refuser func(ip net.IP) bool
	// Maintenant : un signal reçu fait l'essai tout de suite, sans attendre
	// le rythme (bouton « Vérifier maintenant », SPEC § 108). nil : aucun.
	Maintenant <-chan struct{}
	// Tracer : reçoit le chemin réseau vers la cible (SPEC § 248.8), tracé
	// quand la sonde tombe en échec (deuxième échec de suite, une fois par
	// IntervalleTraces au plus) ou sur demande (TracerMaintenant). nil :
	// jamais de trace (agent).
	Tracer           func(Sonde, Trace)
	TracerMaintenant <-chan struct{}
	// Suites : essais ratés de suite gardés d'un lancement à l'autre (SPEC
	// § 274). nil : le compte repart de zéro.
	Suites *Suites
}

// Essayer : un essai, Delai au plus.
func Essayer(ctx context.Context, s Sonde, o Options) Resultat {
	ctx, fin := context.WithTimeout(ctx, Delai)
	defer fin()
	debut := time.Now()
	var r Resultat
	var err error
	switch s.Type {
	case HTTP:
		r, err = essaiHTTP(ctx, s, o)
	case TCP:
		err = essaiTCP(ctx, s.Cible, o)
	case Ping:
		r.Ping, err = essaiPing(ctx, s.Cible, o)
	case DNS:
		err = essaiDNS(ctx, s, o)
	default:
		err = errors.New("type inconnu")
	}
	r.Duree = time.Since(debut)
	if err != nil {
		r.OK, r.Erreur = false, court(err)
		return r
	}
	r.OK = true
	if s.Type == Ping && r.Ping.Recus > 0 {
		r.Duree = r.Ping.Moyenne // aller-retour moyen, comme « ping »
	}
	return r
}

// court : message d'erreur lisible, en français, borné (page Sondes,
// étiquette « erreur »). Les erreurs courantes sont traduites ; les autres
// gardent leur texte, sans la partie « Get "url": » répétée.
func court(err error) string {
	var ne net.Error
	var de *net.DNSError
	var ue *url.Error
	var ce *tls.CertificateVerificationError
	switch {
	case errors.As(err, &de) && de.IsNotFound:
		return "nom inconnu (DNS) : " + de.Name
	case errors.As(err, &de):
		return "DNS injoignable pour " + de.Name
	case errors.As(err, &ne) && ne.Timeout() || errors.Is(err, context.DeadlineExceeded):
		return "pas de réponse en " + Delai.String()
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connexion refusée (port fermé)"
	case errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETUNREACH):
		return "hôte injoignable (réseau)"
	case errors.Is(err, syscall.ECONNRESET):
		return "connexion coupée par le service"
	case errors.As(err, &ce):
		// Textes fixes : le message de Go contient l'heure courante (« current
		// time … is after … ») ; en étiquette, il créait une série de plus à
		// chaque essai (relecture du 21/11).
		var invalide x509.CertificateInvalidError
		var autorite x509.UnknownAuthorityError
		var nom x509.HostnameError
		switch {
		case errors.As(ce.Err, &invalide) && invalide.Reason == x509.Expired:
			return "certificat refusé : expiré ou pas encore valable"
		case errors.As(ce.Err, &autorite):
			return "certificat refusé : autorité inconnue (certificat fait maison ?)"
		case errors.As(ce.Err, &nom):
			return "certificat refusé : il n'est pas fait pour ce nom"
		}
		return "certificat refusé"
	case errors.As(err, &ue):
		err = ue.Err
	}
	m := err.Error()
	// Texte reçu du service jamais recopié (revue du 28/11, M4) : Go cite
	// entre guillemets une réponse mal formée (« malformed HTTP response
	// "SSH-2.0-…" ») ; on ne garde que le début fixe du message.
	if strings.Contains(m, "malformed HTTP") {
		return "réponse HTTP mal formée"
	}
	m = reCitation.ReplaceAllString(m, `"…"`)
	// Revue du 16/12, SPEC § 230.3 : adresses avec port retirées ; le port
	// local change à chaque essai (« read tcp 10.0.0.3:42635->… ») et
	// faisait une nouvelle raison (donc une nouvelle série) à chaque fois.
	m = adresses.SansAdresses(m)
	return raccourcir(m, 160)
}

// reCitation : texte entre guillemets dans un message d'erreur de Go.
var reCitation = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)

func raccourcir(m string, n int) string {
	if len(m) <= n {
		return m
	}
	return m[:n] + "…"
}

// refus : fin du message d'une adresse refusée.
const refus = "refusée pour cette sonde"

// dialer : connexion avec contrôle de l'adresse réellement jointe (après
// résolution, à chaque redirection).
func dialer(o Options) *net.Dialer {
	d := &net.Dialer{Timeout: Delai}
	if o.Refuser != nil {
		d.Control = adresses.Controle(o.Refuser, refus)
	}
	return d
}

func essaiHTTP(ctx context.Context, s Sonde, o Options) (Resultat, error) {
	tr := &http.Transport{DialContext: dialer(o).DialContext, Proxy: nil, DisableKeepAlives: true,
		TLSHandshakeTimeout: Delai, ResponseHeaderTimeout: Delai,
		// #nosec G402 -- choisi par l'administrateur pour un service du LAN
		// au certificat fait maison ; vérifié sinon.
		TLSClientConfig: &tls.Config{InsecureSkipVerify: s.NonVerifie, MinVersion: tls.VersionTLS12}}
	// Relecture du 21/11 : un code attendu 3xx (redirection voulue) est
	// comparé à la première réponse, sans la suivre ; le certificat est
	// toujours celui du site sondé (première réponse), pas du site final.
	var premierTLS *tls.ConnectionState
	var premier http.Header // du site sondé, pas du site final
	var premierCode int
	cl := &http.Client{Transport: tr, Timeout: Delai, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) == 1 && req.Response != nil && req.Response.TLS != nil {
			premierTLS, premier, premierCode = req.Response.TLS, req.Response.Header, req.Response.StatusCode
		}
		if s.Code >= 300 && s.Code < 400 {
			return http.ErrUseLastResponse
		}
		if len(via) > redirectionsMax {
			return errors.New("trop de redirections")
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.Cible, nil)
	if err != nil {
		return Resultat{}, err
	}
	req.Header.Set("User-Agent", "mirador-sonde")
	rep, err := cl.Do(req)
	if err != nil {
		// Certificat refusé : son échéance reste connue (relecture du 21/11 :
		// un certificat expiré faisait disparaître la série, et l'alerte
		// « certificat bientôt expiré » se résolvait au moment de l'expiration).
		// Site sondé déjà joint, échec après une redirection (site suivant en
		// panne ou au certificat refusé) : l'échéance reste celle du site sondé
		// (revue du 25/12, n° 55).
		if premierTLS != nil && len(premierTLS.PeerCertificates) > 0 {
			return Resultat{FinCertificat: premierTLS.PeerCertificates[0].NotAfter}, err
		}
		var ce *tls.CertificateVerificationError
		if errors.As(err, &ce) && len(ce.UnverifiedCertificates) > 0 {
			return Resultat{FinCertificat: ce.UnverifiedCertificates[0].NotAfter}, err
		}
		return Resultat{}, err
	}
	defer rep.Body.Close()
	r := Resultat{Code: rep.StatusCode}
	etatTLS := rep.TLS
	if premierTLS != nil {
		etatTLS = premierTLS
	}
	if etatTLS != nil && len(etatTLS.PeerCertificates) > 0 {
		r.FinCertificat = etatTLS.PeerCertificates[0].NotAfter
	}
	if etatTLS != nil {
		pq := protocole.PostQuantique(etatTLS.CurveID)
		r.PostQuantique = &pq
		r.AutoriteP256 = autoriteP256(etatTLS)
	}
	if premier == nil {
		premier, premierCode = rep.Header, rep.StatusCode
	}
	// Page d'erreur : souvent sans l'en-tête (nginx, sans « always »).
	if req.URL.Scheme == "https" && premierCode < 400 {
		h := aHSTS(premier.Get("Strict-Transport-Security"))
		r.HSTS = &h
	}
	if s.Code != 0 && rep.StatusCode != s.Code || s.Code == 0 && (rep.StatusCode < 200 || rep.StatusCode >= 400) {
		// Corps pas lu : la connexion ne sert qu'une fois. Une page d'erreur qui
		// goutte faisait durer l'essai jusqu'au délai (revue du 22/12, SPEC § 285).
		return r, fmt.Errorf("code %d", rep.StatusCode)
	}
	if s.Contenu != "" || s.ContenuInterdit != "" || s.ChampJSON != "" {
		lire := int64(tailleMaxCorps)
		if s.Contenu == "" && s.ContenuInterdit == "" {
			lire = tailleMaxJSON + 1 // champ JSON seul : 64 Kio (et un octet pour voir le dépassement)
		}
		corps, err := io.ReadAll(io.LimitReader(rep.Body, lire))
		if err != nil {
			return r, err
		}
		if s.Contenu != "" && !strings.Contains(string(corps), s.Contenu) {
			return r, errors.New("contenu attendu absent")
		}
		if s.ContenuInterdit != "" && strings.Contains(string(corps), s.ContenuInterdit) {
			// Texte fixe : le motif est déjà dans le réglage de la sonde.
			return r, errors.New("texte interdit présent dans la page")
		}
		if s.ChampJSON != "" {
			return r, verifierJSON(corps, s.ChampJSON, s.ValeurJSON)
		}
	}
	return r, nil
}

// verifierJSON : le champ (chemin « a.b.0.c ») existe et vaut la valeur
// attendue (texte comparé tel quel ; nombres et booléens écrits comme en
// JSON : 1, 2.5, true). Rien n'est exécuté : simple lecture.
func verifierJSON(corps []byte, champ, attendu string) error {
	if len(corps) > tailleMaxJSON {
		return errors.New("réponse JSON trop grande (64 Kio au plus)")
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(corps))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return errors.New("réponse non JSON")
	}
	for _, morceau := range strings.Split(champ, ".") {
		switch x := v.(type) {
		case map[string]any:
			var ok bool
			if v, ok = x[morceau]; !ok {
				return fmt.Errorf("champ JSON %s absent", champ)
			}
		case []any:
			i, err := strconv.Atoi(morceau)
			if err != nil || i < 0 || i >= len(x) {
				return fmt.Errorf("champ JSON %s absent", champ)
			}
			v = x[i]
		default:
			return fmt.Errorf("champ JSON %s absent", champ)
		}
	}
	if attendu == "" {
		return nil
	}
	var texte string
	switch x := v.(type) {
	case string:
		texte = x
	case json.Number:
		texte = x.String()
		if texte != attendu {
			// Valeur reçue non recopiée : un nombre change souvent d'un essai
			// à l'autre (une série de plus à chaque fois en étiquette,
			// relecture du 21/11).
			return fmt.Errorf("champ JSON %s : valeur différente de l'attendue", champ)
		}
	case bool:
		texte = strconv.FormatBool(x)
	case nil:
		texte = "null"
	default:
		return fmt.Errorf("champ JSON %s : objet ou liste, valeur simple attendue", champ)
	}
	if texte != attendu {
		// Jamais la valeur reçue dans le message (revue du 28/11, M4) :
		// l'étiquette « erreur » remonte au serveur ; un serveur compromis
		// lirait sinon une page du LAN par ce biais.
		return fmt.Errorf("champ JSON %s : valeur différente de l'attendue", champ)
	}
	return nil
}

func essaiTCP(ctx context.Context, cible string, o Options) error {
	c, err := dialer(o).DialContext(ctx, "tcp", cible)
	if err != nil {
		return err
	}
	return c.Close()
}

func essaiDNS(ctx context.Context, s Sonde, o Options) error {
	serveur := s.Cible
	if _, _, err := net.SplitHostPort(serveur); err != nil {
		serveur = net.JoinHostPort(serveur, "53")
	}
	// Vraie question posée au serveur visé (relecture du 21/11) : le
	// résolveur de Go lisait d'abord /etc/hosts du collecteur et ajoutait
	// les domaines de recherche locaux ; un nom présent dans /etc/hosts
	// restait « OK » même serveur DNS arrêté.
	var adresses []string
	inconnu := false
	for _, typ := range []dnsmessage.Type{dnsmessage.TypeA, dnsmessage.TypeAAAA} {
		a, rcode, err := questionDNS(ctx, serveur, s.Question, typ, o)
		if err != nil {
			return err
		}
		inconnu = inconnu || rcode == dnsmessage.RCodeNameError
		adresses = append(adresses, a...)
	}
	if len(adresses) == 0 {
		if inconnu {
			return errors.New("nom inconnu du serveur DNS")
		}
		return errors.New("aucune adresse")
	}
	if s.Contenu != "" {
		// Adresse attendue comparée une fois lue (retour du 19/12) : avant,
		// « 2001:DB8::1 » (majuscules, zéros écrits) ne correspondait jamais
		// à « 2001:db8::1 » reçu.
		attendue := s.Contenu
		if a, err := netip.ParseAddr(attendue); err == nil {
			attendue = a.Unmap().String()
		}
		for _, a := range adresses {
			if a == attendue {
				return nil
			}
		}
		// Adresses reçues jamais recopiées (revue du 28/11, M4).
		return errors.New("réponse DNS différente de l'attendue")
	}
	return nil
}

// questionDNS : une question (A ou AAAA) en UDP, puis en TCP si la réponse
// est tronquée. Renvoie les adresses et le code de retour du serveur.
func questionDNS(ctx context.Context, serveur, nom string, typ dnsmessage.Type, o Options) ([]string, dnsmessage.RCode, error) {
	if !strings.HasSuffix(nom, ".") {
		nom += "." // nom absolu : jamais de domaine de recherche ajouté
	}
	n, err := dnsmessage.NewName(nom)
	if err != nil {
		return nil, 0, fmt.Errorf("question DNS invalide : %w", err)
	}
	var idb [2]byte
	if _, err := rand.Read(idb[:]); err != nil {
		return nil, 0, err
	}
	id := uint16(idb[0])<<8 | uint16(idb[1])
	q := dnsmessage.Message{Header: dnsmessage.Header{ID: id, RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: n, Type: typ, Class: dnsmessage.ClassINET}}}
	paquet, err := q.Pack()
	if err != nil {
		return nil, 0, err
	}
	rep, err := echangeDNS(ctx, "udp", serveur, paquet, o)
	if err == nil && rep.Truncated {
		rep, err = echangeDNS(ctx, "tcp", serveur, paquet, o)
	}
	if err != nil {
		return nil, 0, err
	}
	if rep.ID != id || !rep.Response {
		return nil, 0, errors.New("réponse DNS qui ne correspond pas à la question")
	}
	if rep.RCode != dnsmessage.RCodeSuccess && rep.RCode != dnsmessage.RCodeNameError {
		return nil, rep.RCode, fmt.Errorf("serveur DNS : %s", rep.RCode)
	}
	var adresses []string
	for _, r := range rep.Answers {
		switch b := r.Body.(type) {
		case *dnsmessage.AResource:
			adresses = append(adresses, netip.AddrFrom4(b.A).String())
		case *dnsmessage.AAAAResource:
			adresses = append(adresses, netip.AddrFrom16(b.AAAA).String())
		}
	}
	return adresses, rep.RCode, nil
}

// echangeDNS : envoie la question et lit une réponse (TCP : longueur sur
// 2 octets en tête, RFC 1035 § 4.2.2). Délai : celui du contexte.
func echangeDNS(ctx context.Context, reseau, serveur string, paquet []byte, o Options) (dnsmessage.Message, error) {
	var m dnsmessage.Message
	c, err := dialer(o).DialContext(ctx, reseau, serveur)
	if err != nil {
		return m, err
	}
	defer c.Close()
	if fin, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(fin)
	}
	tampon := make([]byte, 65535)
	var lu int
	if reseau == "tcp" {
		if len(paquet) > 0xFFFF {
			return m, errors.New("question DNS trop longue")
		}
		long := binary.BigEndian.AppendUint16(nil, uint16(len(paquet))) // #nosec G115 -- borné juste au-dessus
		if _, err := c.Write(append(long, paquet...)); err != nil {
			return m, err
		}
		if _, err := io.ReadFull(c, tampon[:2]); err != nil {
			return m, err
		}
		lu = int(tampon[0])<<8 | int(tampon[1])
		if _, err := io.ReadFull(c, tampon[:lu]); err != nil {
			return m, err
		}
	} else {
		if _, err := c.Write(paquet); err != nil {
			return m, err
		}
		if lu, err = c.Read(tampon); err != nil {
			return m, err
		}
	}
	err = m.Unpack(tampon[:lu])
	return m, err
}

// Etiquettes : sonde, type et cible (pour les métriques).
func Etiquettes(s Sonde) [][2]string {
	return [][2]string{{"sonde", s.Nom}, {"type", s.Type}, {"cible", s.Cible}}
}

// Valeurs : métriques d'un essai (nom → valeur).
//   - mirador_sonde_succes : 1 si l'essai a réussi ;
//   - mirador_sonde_duree_secondes : durée de l'essai ;
//   - mirador_sonde_lente : 1 si réussi mais plus lent que le seuil ;
//   - mirador_sonde_code_http : code HTTP reçu (HTTP seulement) ;
//   - mirador_sonde_echecs_suite : essais ratés de suite (SPEC § 244) ;
//   - mirador_sonde_perte_ratio : part des échos perdus (ping, SPEC § 244) ;
//   - mirador_sonde_certificat_fin_timestamp_seconds : fin du certificat
//     (HTTPS) ; mirador_sonde_certificat_alerte_jours : si l'alerte
//     certificat est demandée (SPEC § 81, § 89) ;
//   - mirador_sonde_post_quantique : 1 si l'échange de clés du site résiste à
//     un ordinateur quantique (HTTPS, SPEC § 575) ;
//   - mirador_sonde_autorite_p256 : 1 si une autorité du certificat a une clé
//     P-256 (SPEC § 607) ; absente sinon, pour ne rien coûter aux autres sites.
func Valeurs(s Sonde, r Resultat) map[string]float64 {
	_, lente := s.Durees()
	v := map[string]float64{
		"mirador_sonde_succes":         bool01(r.OK),
		"mirador_sonde_duree_secondes": r.Duree.Seconds(),
		"mirador_sonde_lente":          bool01(r.OK && r.Duree > lente),
		SerieEchecsSuite:               float64(r.EchecsSuite),
	}
	if r.Rapproche && !r.OK {
		delete(v, "mirador_sonde_succes") // déjà à 0 depuis l'essai d'avant
	}
	if s.Type == Ping && r.Ping.Envoyes > 0 {
		v["mirador_sonde_perte_ratio"] = r.Ping.Perte()
	}
	if s.Type == HTTP && r.Code > 0 {
		v["mirador_sonde_code_http"] = float64(r.Code)
	}
	// Fin du certificat : toujours (jours restants affichés, SPEC § 89) ;
	// seuil d'alerte seulement si demandé sur la sonde.
	if !r.FinCertificat.IsZero() {
		v["mirador_sonde_certificat_fin_timestamp_seconds"] = float64(r.FinCertificat.Unix())
		if s.Certificat > 0 {
			v["mirador_sonde_certificat_alerte_jours"] = float64(s.Certificat)
		}
	}
	if r.TLSAncien != nil {
		v["mirador_sonde_tls_ancien"] = bool01(*r.TLSAncien)
	}
	if r.HSTS != nil {
		v["mirador_sonde_hsts"] = bool01(*r.HSTS)
	}
	if r.PostQuantique != nil {
		v["mirador_sonde_post_quantique"] = bool01(*r.PostQuantique)
	}
	if r.AutoriteP256 {
		v["mirador_sonde_autorite_p256"] = 1
	}
	return v
}

// aHSTS : « max-age=31536000; includeSubDomains ». max-age=0 retire la
// protection.
func aHSTS(v string) bool {
	for _, m := range strings.Split(v, ";") {
		cle, x, _ := strings.Cut(strings.TrimSpace(m), "=")
		if strings.EqualFold(strings.TrimSpace(cle), "max-age") {
			n, err := strconv.ParseInt(strings.Trim(strings.TrimSpace(x), `"`), 10, 64)
			return err == nil && n > 0
		}
	}
	return false
}

func bool01(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// Texte : « OK · 41 ms », « Échec : code 502 » (page Sondes).
func (r Resultat) Texte() string {
	if !r.OK {
		return "Échec : " + r.Erreur
	}
	return "OK · " + durees.Mesure(r.Duree.Seconds())
}

// decalage : attente avant le premier essai, tirée du nom (toujours la
// même pour une sonde), entre 0 et l'intervalle (une minute au plus).
func decalage(nom string, intervalle time.Duration) time.Duration {
	var h uint32
	for i := 0; i < len(nom); i++ { // octets : pas de conversion signée
		h = h*31 + uint32(nom[i])
	}
	return time.Duration(h%uint32(min(intervalle, etalementMax)/time.Millisecond)) * time.Millisecond // #nosec G115 -- une minute au plus
}

// places : essais en cours en même temps dans ce processus (collecteur ou
// serveur). Avec 1 000 sondes (retour du 12/12) : pas 1 000 connexions
// d'un coup ; une sonde qui attend sa place est faite un peu plus tard.
var places = make(chan struct{}, EssaisSimultanes)

// essayerPlace : un essai, puis sa place rendue quoi qu'il arrive (une place
// perdue à chaque erreur finirait par arrêter toutes les sondes, SPEC § 552).
func essayerPlace(ctx context.Context, s Sonde, o Options) Resultat {
	defer func() { <-places }()
	return Essayer(ctx, s, o)
}

// Tourner : essais d'une sonde à son rythme jusqu'à l'arrêt de ctx ;
// chaque résultat est passé à rendre. Premier essai décalé d'après le nom
// pour étaler les sondes : sur l'intervalle, une minute au plus (avant le
// 12/12 : 0 à 10 s, soit 100 essais par seconde avec 1 000 sondes).
func Tourner(ctx context.Context, s Sonde, o Options, rendre func(Sonde, Resultat)) {
	intervalle, _ := s.Durees()
	attente := decalage(s.Nom, intervalle)
	echecs := o.Suites.lire(s) // essais ratés de suite (alerte SondeEnEchec, SPEC § 244)
	var derniereTrace time.Time
	var tlsAncien *bool
	var tlsLe time.Time
	tracer := func() {
		derniereTrace = time.Now()
		go func() {
			defer gardien.Rattraper("trace d'une sonde")
			if tr := Tracer(ctx, s, o); ctx.Err() == nil {
				o.Tracer(s, tr)
			}
		}()
	}
	premier := true
	for {
		minuterie := time.NewTimer(attente)
		demande := false // « Vérifier maintenant »
	attendre:
		select {
		case <-ctx.Done():
			minuterie.Stop()
			return
		case <-minuterie.C:
		case <-o.Maintenant: // demandé dans l'interface : rythme repris ensuite
			minuterie.Stop()
			demande = true
		case <-o.TracerMaintenant: // trace demandée : l'essai garde son rythme
			if o.Tracer != nil {
				tracer()
			}
			goto attendre
		}
		select {
		case places <- struct{}{}:
		case <-ctx.Done():
			return
		}
		r := essayerPlace(ctx, s, o)
		r.TLSAncien = tlsAncien
		if !r.OK && ctx.Err() != nil {
			return // essai coupé par l'arrêt : pas de faux échec (relecture du 21/11)
		}
		if r.OK {
			r.Retour = echecs >= 2
			echecs = 0
		} else {
			echecs++
		}
		o.Suites.noter(s, echecs, time.Now())
		r.EchecsSuite, r.Rapproche = echecs, attente < intervalle && !premier && !demande
		premier = false
		rendre(s, r)
		// Une fois par jour, après avoir rendu le résultat : un site qui ne
		// répond pas aux vieilles versions fait attendre. Joint à l'essai suivant.
		if r.OK && s.Type == HTTP && (tlsLe.IsZero() || time.Since(tlsLe) >= intervalleTLS) {
			tlsLe = time.Now()
			if v := accepteTLSAncien(ctx, s, o); v != nil {
				tlsAncien = v
			}
		}
		// Sonde qui tombe en échec (deux de suite, comme l'alerte) : chemin
		// réseau tracé en fond, une fois par IntervalleTraces au plus.
		if echecs == 2 && o.Tracer != nil && time.Since(derniereTrace) >= IntervalleTraces {
			tracer()
		}
		attente = AttenteApres(echecs, intervalle)
	}
}

// SerieEchecsSuite : échecs de suite d'une sonde. Lue par le serveur dès la
// réception : les alertes sont réévaluées quand elle tombe ou revient.
const SerieEchecsSuite = "mirador_sonde_echecs_suite"

// Essais rapprochés après un échec (SPEC § 523) : une vraie panne est
// confirmée sans attendre tout l'intervalle (une minute par défaut). Le
// troisième essai tombe avant l'envoi du message (10 s de regroupement) : un
// service qui redémarre en moins d'une demi-minute n'envoie rien.
const (
	delaiConfirmation = 20 * time.Second
	delaiRetour       = 8 * time.Second
)

// AttenteApres : temps avant l'essai suivant, après echecs essais ratés de suite.
func AttenteApres(echecs int, intervalle time.Duration) time.Duration {
	switch echecs {
	case 1:
		return min(delaiConfirmation, intervalle)
	case 2:
		return min(delaiRetour, intervalle)
	}
	return intervalle
}
