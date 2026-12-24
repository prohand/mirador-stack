// SPDX-License-Identifier: GPL-3.0-or-later

package adresses

import (
	"crypto/tls"
	"net"
	"net/http"
	"time"
)

// RefusLocal : adresses jamais jointes par les connexions que l'administrateur
// règle (SSO, sauvegardes, certificats) : la machine elle-même et le lien
// local. Le réseau privé reste permis (NAS, fournisseur interne). Variable :
// les tests joignent leurs serveurs simulés sur 127.0.0.1.
var RefusLocal = LocaleOuLienLocal

// NumeroteurLAN : connexions vérifiées à l'adresse réellement jointe.
func NumeroteurLAN(delai time.Duration) *net.Dialer {
	return &net.Dialer{Timeout: delai, KeepAlive: 30 * time.Second,
		Control: Controle(func(ip net.IP) bool { return RefusLocal(ip) }, "refusée (machine du serveur ou lien local)")}
}

// ClientLAN : client HTTP avec ce contrôle, sans suivre les redirections, TLS
// 1.2 au moins. delai : durée totale au plus (0 : celle du contexte).
func ClientLAN(delai time.Duration) *http.Client {
	return &http.Client{
		Timeout: delai,
		Transport: &http.Transport{
			Proxy:               http.ProxyFromEnvironment,
			DialContext:         NumeroteurLAN(10 * time.Second).DialContext,
			TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
			TLSHandshakeTimeout: 10 * time.Second,
			ForceAttemptHTTP2:   true,
			MaxIdleConns:        4,
			IdleConnTimeout:     90 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
