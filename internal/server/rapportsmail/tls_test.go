// SPDX-License-Identifier: GPL-3.0-or-later

package rapportsmail

import (
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
)

func tlsServeur(c net.Conn, srv *httptest.Server) net.Conn {
	return tls.Server(c, &tls.Config{Certificates: srv.TLS.Certificates, MinVersion: tls.VersionTLS12})
}

func tlsClient(srv *httptest.Server) *tls.Config {
	return srv.Client().Transport.(*http.Transport).TLSClientConfig
}
