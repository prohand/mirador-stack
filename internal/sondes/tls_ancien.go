// SPDX-License-Identifier: GPL-3.0-or-later

package sondes

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/url"
	"os"
	"time"
)

// intervalleTLS : une connexion de plus par site et par jour.
const (
	intervalleTLS  = 24 * time.Hour
	delaiTLSAncien = 4 * time.Second
)

// accepteTLSAncien : le site accepte-t-il encore TLS 1.0 ou 1.1, abandonnés
// depuis 2021 (RFC 8996) ? Seule la poignée de main est faite, rien n'est
// demandé au site. nil : pas de réponse, ou pas un site HTTPS (SPEC § 370).
func accepteTLSAncien(ctx context.Context, s Sonde, o Options) *bool {
	u, err := url.Parse(s.Cible)
	if err != nil || u.Scheme != "https" {
		return nil
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	ctx, fin := context.WithTimeout(ctx, delaiTLSAncien)
	defer fin()
	c, err := dialer(o).DialContext(ctx, "tcp", net.JoinHostPort(u.Hostname(), port))
	if err != nil {
		return nil
	}
	defer c.Close()
	// #nosec G402 -- vieille version demandée exprès, pour savoir si elle est
	// acceptée ; aucune donnée n'est envoyée ni lue, le certificat ne compte pas.
	t := tls.Client(c, &tls.Config{ServerName: u.Hostname(), InsecureSkipVerify: true,
		MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS11, CipherSuites: suitesAnciennes()})
	err = t.HandshakeContext(ctx)
	accepte := err == nil
	var delai net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || errors.Is(err, os.ErrDeadlineExceeded) ||
		errors.As(err, &delai) && delai.Timeout() {
		return nil
	}
	return &accepte
}

// suitesAnciennes : tout ce que Go connaît pour TLS 1.0 et 1.1, même ce qu'il
// ne propose plus de lui-même.
func suitesAnciennes() (out []uint16) {
	for _, l := range [][]*tls.CipherSuite{tls.CipherSuites(), tls.InsecureCipherSuites()} {
		for _, c := range l {
			for _, v := range c.SupportedVersions {
				if v <= tls.VersionTLS11 {
					out = append(out, c.ID)
					break
				}
			}
		}
	}
	return out
}
