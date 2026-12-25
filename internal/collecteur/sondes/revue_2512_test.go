// SPDX-License-Identifier: GPL-3.0-or-later

package sondes

import (
	"context"
	"crypto/tls"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"testing"

	"mirador-stack/internal/agent/config"
)

// Revue du 25/12, n° 54 : échéance lue sur un vieil équipement qui n'accepte
// que l'échange de clé RSA (y compris en TLS 1.0).
func TestCertificatVieilEquipement(t *testing.T) {
	ancien := controleLAN
	controleLAN = nil // boucle locale
	defer func() { controleLAN = ancien }()
	for _, c := range []struct {
		version, suite uint16
	}{{tls.VersionTLS12, tls.TLS_RSA_WITH_AES_128_GCM_SHA256}, {tls.VersionTLS10, tls.TLS_RSA_WITH_3DES_EDE_CBC_SHA}} {
		srv := httptest.NewUnstartedServer(http.NotFoundHandler())
		srv.Config.ErrorLog = log.New(io.Discard, "", 0)
		srv.TLS = &tls.Config{MinVersion: tls.VersionTLS10, MaxVersion: c.version, CipherSuites: []uint16{c.suite}}
		srv.StartTLS()
		r, err := Sonder(context.Background(), config.Sonde{Machine: "switch", Adresse: srv.Listener.Addr().String()})
		if err != nil || !r.Fin.Equal(srv.Certificate().NotAfter) {
			t.Errorf("%s : fin %v, %v", tls.CipherSuiteName(c.suite), r.Fin, err)
		}
		srv.Close()
	}
}
