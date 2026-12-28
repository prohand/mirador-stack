// SPDX-License-Identifier: GPL-3.0-or-later

package envoi

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"sync/atomic"
	"time"
)

// autorites : autorités de confiance des échanges avec mirador-server ; nil :
// celles du système (défaut). Réglée une fois au démarrage (MIRADOR_CA).
var autorites atomic.Pointer[x509.CertPool]

// proxyImpose : proxy réglé par MIRADOR_PROXY (SPEC § 174) ; nil : celui
// des variables d'environnement (défaut). Réglé une fois au démarrage.
var proxyImpose atomic.Pointer[reglageProxy]

// reglageProxy : u nil = connexion directe, sans proxy.
type reglageProxy struct{ u *url.URL }

// ReglerProxy impose le proxy des échanges avec mirador-server : u nil et
// direct vrai = jamais de proxy ; u nil et direct faux = variables
// d'environnement (HTTPS_PROXY, NO_PROXY). Le tunnel (CONNECT) ne voit
// que l'adresse du serveur : le TLS reste de bout en bout.
func ReglerProxy(u *url.URL, direct bool) {
	if u == nil && !direct {
		proxyImpose.Store(nil)
		return
	}
	proxyImpose.Store(&reglageProxy{u: u})
}

// proxyServeur : fonction Proxy du transport.
func proxyServeur(r *http.Request) (*url.URL, error) {
	if p := proxyImpose.Load(); p != nil {
		return p.u, nil
	}
	return http.ProxyFromEnvironment(r)
}

// tailleMaxCA : un fichier d'autorités plus gros est refusé (protection mémoire).
const tailleMaxCA = 1 << 20

// ChargerAutorites ajoute aux autorités du système celles du fichier PEM
// (MIRADOR_CA, SPEC § 169 : PKI d'entreprise). Le fichier doit contenir au
// moins un certificat d'autorité (CA) ; il ne remplace pas celles du système
// (un certificat public reste accepté).
func ChargerAutorites(chemin string) (int, error) {
	f, err := os.Open(chemin) // #nosec G304 -- chemin donné par l'admin (agent.conf)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	brut, err := io.ReadAll(io.LimitReader(f, tailleMaxCA+1))
	if err != nil {
		return 0, err
	}
	if len(brut) > tailleMaxCA {
		return 0, errors.New("fichier trop gros (1 Mio au plus)")
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool() // système sans magasin lisible : le fichier seul
	}
	n := 0
	for reste := brut; ; {
		var bloc *pem.Block
		bloc, reste = pem.Decode(reste)
		if bloc == nil {
			break
		}
		if bloc.Type != "CERTIFICATE" {
			continue
		}
		c, err := x509.ParseCertificate(bloc.Bytes)
		if err != nil {
			return 0, fmt.Errorf("certificat illisible : %w", err)
		}
		if !c.IsCA {
			return 0, fmt.Errorf("« %s » n'est pas une autorité de certification (CA)", c.Subject.CommonName)
		}
		pool.AddCert(c)
		n++
	}
	if n == 0 {
		return 0, errors.New("aucun certificat PEM dans le fichier")
	}
	autorites.Store(pool)
	return n, nil
}

// Connexion bloquée (retour du 25/11, ansible) : après une coupure du
// serveur, l'agent gardait une connexion HTTP/2 vers le VPS qui ne
// répondait plus ; chaque envoi attendait 30 s puis abandonnait, pendant
// plusieurs minutes, alors qu'une connexion neuve (curl) répondait en
// 0,07 s. Deux protections :
//   - TransportServeur : HTTP/2 vérifie la connexion par un « ping » quand
//     rien n'est reçu pendant 20 s, et la ferme sans réponse en 10 s ;
//   - Renouveleur : après 2 délais dépassés d'affilée, les connexions au
//     repos sont fermées ; l'envoi suivant en ouvre une neuve.
// Coût : un ping (quelques dizaines d'octets) par connexion silencieuse
// toutes les 20 s, rien d'autre.

const (
	pingApres       = 20 * time.Second
	pingSansReponse = 10 * time.Second
	ecritureBloquee = 15 * time.Second
	// delaisAvantRenouvellement : délais dépassés d'affilée avant de
	// fermer les connexions.
	delaisAvantRenouvellement = 2
)

// TransportServeur : transport HTTPS des échanges avec mirador-server
// (TLS 1.2 minimum, autorités du système, proxy imposé ou de l'environnement,
// vérification des connexions HTTP/2). Le même pour tous après
// PartagerConnexion.
func TransportServeur() *http.Transport {
	if t := partage.Load(); t != nil {
		return t
	}
	return nouveauTransport()
}

// partage : transport commun des échanges avec mirador-server ; nil : chacun
// le sien (essais).
var partage atomic.Pointer[http.Transport]

// PartagerConnexion (SPEC § 469) : métriques, logs, configuration, battement et
// NetFlow passent par la même connexion HTTP/2, au lieu d'une chacun : moins de
// négociations TLS et de « ping », moins de mémoire sur le serveur. Derrière un
// proxy HTTP/1.1, les connexions se réutilisent de l'un à l'autre. À appeler au
// démarrage, après MIRADOR_CA et le proxy.
func PartagerConnexion() {
	if t := partage.Swap(nouveauTransport()); t != nil {
		t.CloseIdleConnections()
	}
}

func nouveauTransport() *http.Transport {
	return &http.Transport{
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: autorites.Load()},
		MaxIdleConns:        4,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
		ForceAttemptHTTP2:   true,
		Proxy:               proxyServeur,
		HTTP2: &http.HTTP2Config{
			SendPingTimeout:  pingApres,
			PingTimeout:      pingSansReponse,
			WriteByteTimeout: ecritureBloquee,
		},
	}
}

// DelaiDepasse : l'erreur est une absence de réponse (pas un refus).
func DelaiDepasse(err error) bool {
	if err == nil {
		return false
	}
	var ne net.Error
	return errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout())
}

// Renouveleur compte les délais dépassés d'affilée d'un client et ferme ses
// connexions au repos quand il y en a trop. Non partagé entre goroutines.
type Renouveleur struct {
	delais int
}

// Noter : à appeler après chaque requête. Renvoie vrai si les connexions
// viennent d'être fermées (pour le journal).
func (r *Renouveleur) Noter(c *http.Client, err error) bool {
	if !DelaiDepasse(err) {
		r.delais = 0
		return false
	}
	if r.delais++; r.delais < delaisAvantRenouvellement || c == nil {
		return false
	}
	r.delais = 0
	c.CloseIdleConnections()
	return true
}
