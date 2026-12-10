// SPDX-License-Identifier: GPL-3.0-or-later

// Package web : les deux serveurs HTTP de mirador-server (SPEC.md § 5).
//
//   - écoute « agents » : API /api/agent/v1/… (token par machine) ;
//   - écoute « interface » : pages et API de l'interface (session + 2FA, étape 5).
//
// Les deux sont séparées : une faille ou une surcharge d'un côté ne donne pas
// accès à l'autre, et nginx peut appliquer des règles différentes (liste d'IP,
// filtrage géographique…).
package web

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"
)

// Options des serveurs.
type Options struct {
	EcouteAgents    string
	EcouteInterface string
	TLSCertificat   string
	TLSCle          string
	// TLS automatique (SPEC § 167) : noms servis, contact, annuaire ACME
	// (vide : Let's Encrypt) et dossier où garder comptes et certificats.
	TLSAuto         []string
	TLSAutoEmail    string
	TLSAutoAnnuaire string
	TLSAutoCache    string
	// TLS12 : TLS 1.2 accepté en plus de 1.3 (anciens Windows, SPEC § 168),
	// imposé par server.conf. TLS12Reglage : même chose, réglée dans
	// l'interface (Sécurité) et lue à chaque connexion, sans redémarrage
	// (SPEC § 171) ; nil = pas de réglage. L'un OU l'autre suffit.
	TLS12        bool
	TLS12Reglage func() bool
	Proxys       []netip.Prefix // adresses de nginx (X-Forwarded-For accepté)
	// AgentsEnDirect : l'écoute des agents répond aussi aux connexions qui
	// ne viennent pas du proxy déclaré (MIRADOR_AGENTS_SEULEMENT_PROXY=non).
	// Par défaut (faux), même filtre que l'interface (SPEC § 181 (revue du
	// 10/12)).
	AgentsEnDirect bool
	Journal        *slog.Logger
	// Agents et Interface : gestionnaires des routes (fournis par le serveur).
	Agents    http.Handler
	Interface http.Handler
}

// Serveurs : les deux serveurs HTTP.
type Serveurs struct {
	agents, iface *http.Server
	opt           Options
	// annuler : annule le contexte de base de toutes les requêtes, au
	// début de l'arrêt (revue du 29/11, S4) : Shutdown n'annule rien, et
	// les flux en direct (SSE) retenaient l'arrêt jusqu'au délai.
	annuler context.CancelFunc
}

// Limites communes (protection contre les clients lents ou trop bavards).
const (
	tailleMaxEntetes = 16 << 10
	delaiEntetes     = 10 * time.Second
	delaiLecture     = 60 * time.Second
	delaiEcriture    = 60 * time.Second
	delaiInactif     = 120 * time.Second
)

// Nouveau prépare les deux serveurs (sans les démarrer).
func Nouveau(opt Options) *Serveurs {
	cfgTLS := &tls.Config{MinVersion: tls.VersionTLS13}
	if len(opt.TLSAuto) > 0 {
		cfgTLS = configTLSAuto(opt)
	}
	choisirTLS12(cfgTLS, func() bool { return opt.TLS12 || (opt.TLS12Reglage != nil && opt.TLS12Reglage()) })
	base, annuler := context.WithCancel(context.Background())
	nouveau := func(adr string, h http.Handler) *http.Server {
		return &http.Server{
			BaseContext:       func(net.Listener) context.Context { return base },
			Addr:              adr,
			Handler:           h,
			ReadHeaderTimeout: delaiEntetes,
			ReadTimeout:       delaiLecture,
			WriteTimeout:      delaiEcriture,
			IdleTimeout:       delaiInactif,
			MaxHeaderBytes:    tailleMaxEntetes,
			TLSConfig:         cfgTLS,
			ErrorLog:          slog.NewLogLogger(opt.Journal.Handler(), slog.LevelDebug),
		}
	}
	ip := IPClient(opt.Proxys)
	iface := ip(EntetesSecurite(opt.Interface))
	// Revue du 28/11 : nginx déclaré et pas de TLS ici, l'interface ne
	// répond qu'à nginx et à la machine elle-même (healthcheck Docker).
	if len(opt.Proxys) > 0 && !opt.tlsActif() {
		iface = SeulementProxy(opt.Proxys, opt.Journal)(iface)
	}
	// SPEC § 181 (revue du 10/12) : même filtre pour l'écoute des agents.
	// Avant, un autre conteneur du réseau Docker joignait le 9440 en
	// direct, sans la liste d'adresses ni les limites du proxy (un token
	// volé s'en servait depuis n'importe où sur ce réseau). Toutes les
	// installations documentées passent par le proxy ; pour un cas qui
	// joint le 9440 en direct : MIRADOR_AGENTS_SEULEMENT_PROXY=non.
	agents := ip(opt.Agents)
	if len(opt.Proxys) > 0 && !opt.tlsActif() && !opt.AgentsEnDirect {
		agents = seulementProxy(opt.Proxys, opt.Journal,
			"agents : connexion directe refusée (ni le proxy déclaré dans MIRADOR_PROXY, ni la machine elle-même ; MIRADOR_AGENTS_SEULEMENT_PROXY=non pour l'accepter)",
			"accès direct refusé : passer par l'adresse d'ingestion habituelle (proxy)")(agents)
	}
	return &Serveurs{
		annuler: annuler,
		opt:     opt,
		agents:  nouveau(opt.EcouteAgents, agents),
		iface:   nouveau(opt.EcouteInterface, iface),
	}
}

// suitesTLS12 : seules suites TLS 1.2 acceptées : échange de clé ECDHE
// (confidentialité persistante) et chiffrement authentifié (GCM,
// ChaCha20). Celles de Windows Server 2016/2019 et Windows 10 sont
// dedans (ECDHE-RSA et ECDHE-ECDSA avec AES-GCM). TLS 1.3 reste préféré.
var suitesTLS12 = []uint16{
	tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
	tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
	tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
	tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
	tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
	tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
}

// errTLS12Ferme : client sans TLS 1.3 alors que TLS 1.2 n'est pas permis.
var errTLS12Ferme = errors.New("TLS 1.2 refusé : seul TLS 1.3 est accepté (option « Accepter TLS 1.2 » dans Sécurité, ou MIRADOR_TLS_12=oui)") // i18n:non

// choisirTLS12 : TLS 1.2 possible (suites ci-dessus seulement), mais
// décidé à chaque connexion par permis() (server.conf ou interface, SPEC
// § 171). Quand il n'est pas permis, un client qui ne propose pas TLS 1.3
// est refusé : même effet que MinVersion 1.3. Un client qui propose TLS 1.3
// l'obtient toujours (Go choisit la version la plus haute), et la
// protection contre le déclassement de TLS 1.3 reste active. Les
// certificats ne changent pas (aucune autre configuration renvoyée).
func choisirTLS12(c *tls.Config, permis func() bool) {
	c.MinVersion = tls.VersionTLS12
	c.CipherSuites = suitesTLS12
	c.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		if permis() || slices.Contains(hello.SupportedVersions, tls.VersionTLS13) {
			return nil, nil
		}
		return nil, errTLS12Ferme
	}
}

// tlsActif : le TLS est fait ici (fichiers ou automatique).
func (o Options) tlsActif() bool { return o.TLSCertificat != "" || len(o.TLSAuto) > 0 }

// configTLSAuto : certificat obtenu et renouvelé seul par ACME (défi
// TLS-ALPN-01 : l'autorité joint le port 443, qui doit mener à l'une des
// deux écoutes). Seuls les noms déclarés sont servis : un nom inconnu ne
// déclenche aucune demande. Comptes et certificats restent dans le dossier
// des données (0700), réutilisés au redémarrage.
func configTLSAuto(opt Options) *tls.Config {
	m := &autocert.Manager{
		Prompt:     autocert.AcceptTOS,
		HostPolicy: autocert.HostWhitelist(opt.TLSAuto...),
		Cache:      autocert.DirCache(opt.TLSAutoCache),
		Email:      opt.TLSAutoEmail,
	}
	if opt.TLSAutoAnnuaire != "" {
		m.Client = &acme.Client{DirectoryURL: opt.TLSAutoAnnuaire}
	}
	cfg := m.TLSConfig()
	// Échec d'obtention (DNS, port 443 fermé, limite de l'autorité…) : sans
	// ce message, il ne serait visible qu'en debug (erreur de poignée de
	// main TLS). Au plus une fois par minute ; noms non déclarés ignorés
	// (balayages d'Internet).
	obtenir := cfg.GetCertificate
	var dernier atomic.Int64
	cfg.GetCertificate = func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
		c, err := obtenir(hello)
		if err != nil && slices.Contains(opt.TLSAuto, strings.ToLower(hello.ServerName)) {
			if t := time.Now().Unix(); t-dernier.Load() >= 60 {
				dernier.Store(t)
				opt.Journal.Warn("certificat TLS automatique indisponible", "nom", hello.ServerName, "erreur", err)
			}
		}
		return c, err
	}
	return cfg
}

// Demarrer ouvre les deux écoutes ; une erreur d'ouverture est renvoyée tout
// de suite (port occupé…), les erreurs ultérieures vont dans le journal.
func (s *Serveurs) Demarrer() error {
	for _, srv := range []*http.Server{s.agents, s.iface} {
		l, err := net.Listen("tcp", srv.Addr)
		if err != nil {
			return err
		}
		go func(srv *http.Server, l net.Listener) {
			var err error
			switch {
			case len(s.opt.TLSAuto) > 0:
				// Certificat fourni par TLSConfig.GetCertificate (ACME).
				err = srv.ServeTLS(l, "", "")
			case s.opt.TLSCertificat != "":
				err = srv.ServeTLS(l, s.opt.TLSCertificat, s.opt.TLSCle)
			default:
				err = srv.Serve(l)
			}
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				s.opt.Journal.Error("serveur HTTP arrêté", "adresse", srv.Addr, "erreur", err)
			}
		}(srv, l)
	}
	return nil
}

// Arreter ferme les écoutes, annule les requêtes en cours (flux en direct
// compris : ils s'arrêtent tout de suite) et leur laisse au plus delai pour
// répondre. Les deux serveurs s'arrêtent en même temps.
func (s *Serveurs) Arreter(delai time.Duration) {
	ctx, annuler := context.WithTimeout(context.Background(), delai)
	defer annuler()
	s.annuler()
	var wg sync.WaitGroup
	for _, srv := range []*http.Server{s.agents, s.iface} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = srv.Shutdown(ctx)
		}()
	}
	wg.Wait()
}

// --- IP du client ------------------------------------------------------------------

type cleIP struct{}

// AdresseClient renvoie l'IP du client calculée par IPClient.
func AdresseClient(r *http.Request) netip.Addr {
	if a, ok := r.Context().Value(cleIP{}).(netip.Addr); ok {
		return a
	}
	return netip.Addr{}
}

// IPClient : l'adresse du client est celle de la connexion, SAUF si la
// connexion vient d'un proxy de confiance (nginx) : on prend alors la
// dernière adresse de X-Forwarded-For (celle ajoutée par nginx). Un client ne
// peut donc pas se faire passer pour une autre adresse en écrivant lui-même
// cet en-tête (SPEC.md § 11.2).
func IPClient(proxys []netip.Prefix) func(http.Handler) http.Handler {
	return func(suite http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := adresseConnexion(r.RemoteAddr)
			if deConfiance(ip, proxys) {
				// Toutes les lignes de l'en-tête, jointes (revue du 10/12,
				// SPEC § 181) : Header.Get ne lit que la première ; un client
				// qui envoie son propre X-Forwarded-For, suivi de la ligne
				// ajoutée par le proxy, aurait choisi son adresse.
				if x := strings.Join(r.Header.Values("X-Forwarded-For"), ","); x != "" {
					parties := strings.Split(x, ",")
					if a, err := netip.ParseAddr(strings.TrimSpace(parties[len(parties)-1])); err == nil {
						ip = a.Unmap()
					}
				}
			}
			suite.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), cleIP{}, ip)))
		})
	}
}

// --- Accès direct à l'interface ------------------------------------------------------

// SeulementProxy : l'interface ne répond qu'aux connexions venues d'un proxy
// déclaré (MIRADOR_PROXY, nginx) ou de la boucle locale (127.0.0.0/8, ::1 :
// healthcheck Docker « mirador-server -sante »). Revue du 28/11 : sans ce
// filtre, un autre conteneur du réseau Docker « obs » joignait l'interface
// en direct, sans la liste d'adresses, le filtrage géographique, les
// limites de débit de nginx ni HTTPS (mot de passe et 2FA restaient
// exigés). Refus : 403 et une ligne de journal, au plus une toutes les 10 s
// (diagnostic d'un MIRADOR_PROXY faux, CrowdSec). Coût : une comparaison
// d'adresse par requête.
func SeulementProxy(proxys []netip.Prefix, journal *slog.Logger) func(http.Handler) http.Handler {
	return seulementProxy(proxys, journal,
		"interface : connexion directe refusée (ni nginx déclaré dans MIRADOR_PROXY, ni la machine elle-même)",
		"accès direct refusé : passer par l'adresse habituelle de l'interface")
}

// seulementProxy : filtre de SeulementProxy, avec la ligne de journal et
// le texte de la réponse propres à chaque écoute (interface, agents).
func seulementProxy(proxys []netip.Prefix, journal *slog.Logger, ligne, reponse string) func(http.Handler) http.Handler {
	var (
		mu       sync.Mutex
		dernier  time.Time
		ignorees int
	)
	noter := func(ip netip.Addr, chemin string) {
		mu.Lock()
		defer mu.Unlock()
		if time.Since(dernier) < intervalleJournalRefus {
			ignorees++
			return
		}
		if journal != nil {
			journal.Warn(ligne, "ip", ip.String(), "chemin", chemin, "refus_non_notes", ignorees)
		}
		dernier, ignorees = time.Now(), 0
	}
	return func(suite http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := adresseConnexion(r.RemoteAddr)
			if !ip.IsLoopback() && !deConfiance(ip, proxys) {
				noter(ip, r.URL.Path)
				http.Error(w, reponse, http.StatusForbidden)
				return
			}
			suite.ServeHTTP(w, r)
		})
	}
}

// intervalleJournalRefus : une ligne de journal au plus par intervalle pour
// les connexions directes refusées (pas d'inondation du journal).
const intervalleJournalRefus = 10 * time.Second

func adresseConnexion(remote string) netip.Addr {
	if ap, err := netip.ParseAddrPort(remote); err == nil {
		return ap.Addr().Unmap()
	}
	a, _ := netip.ParseAddr(remote)
	return a.Unmap()
}

func deConfiance(ip netip.Addr, proxys []netip.Prefix) bool {
	for _, p := range proxys {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// --- En-têtes de sécurité de l'interface -------------------------------------------

// CSP stricte : aucun script ni style en ligne, aucune ressource externe
// (tout est embarqué), pas d'intégration dans un cadre (SPEC.md § 11.1).
const csp = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
	"connect-src 'self'; font-src 'self'; object-src 'none'; base-uri 'none'; " +
	"form-action 'self'; frame-ancestors 'none'"

// EntetesSecurite ajoute les en-têtes de sécurité à toutes les réponses de
// l'interface.
func EntetesSecurite(suite http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Permissions-Policy", "geolocation=(), microphone=(), camera=(), payment=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		// HSTS : nginx le pose déjà ; on le pose aussi si TLS est fait ici.
		if r.TLS != nil {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		suite.ServeHTTP(w, r)
	})
}
