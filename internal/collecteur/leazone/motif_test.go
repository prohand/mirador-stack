// SPDX-License-Identifier: GPL-3.0-or-later

package leazone

import (
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"syscall"
	"testing"
)

// Chaque cause courante donne son motif, même enveloppée comme le fait
// net/http (url.Error, net.OpError).
func TestMotif(t *testing.T) {
	op := func(e error) error {
		return fmt.Errorf("Leazone : %w", &url.Error{Op: "Get", URL: "https://x", Err: &net.OpError{Op: "dial", Net: "tcp", Err: e}})
	}
	for attendu, err := range map[string]error{
		MotifDNS:           op(&net.DNSError{Err: "no such host", Name: "dhcp.lan", IsNotFound: true}),
		MotifInjoignable:   op(os.NewSyscallError("connect", syscall.ETIMEDOUT)),
		MotifRefuse:        op(os.NewSyscallError("connect", syscall.ECONNREFUSED)),
		MotifCertificatNom: op(x509.HostnameError{Certificate: &x509.Certificate{}, Host: "dhcpdns01"}),
		MotifCertificat:    op(x509.UnknownAuthorityError{}),
		MotifEmpreinte:     op(errEmpreinte),
		MotifHorsLAN:       op(errors.New("adresse 203.0.113.1 hors du LAN refusée")),
		MotifJeton:         errJeton,
		MotifDroits:        errDroits,
		MotifReponse:       fmt.Errorf("%w (trop grande)", errReponse),
		MotifHTTP:          errors.New("Leazone : /dhcp/scopes → HTTP 502"),
		MotifSecret:        errSecret,
		MotifAutre:         errors.New("autre chose"),
	} {
		if m := Motif(err); m != attendu {
			t.Errorf("%v : motif %q, attendu %q", err, m, attendu)
		}
	}
	if Motif(nil) != "" {
		t.Error("pas d'erreur : motif non vide")
	}
}

// Délai dépassé (i/o timeout du dial, cas du 08/12) : « injoignable ».
func TestMotifDelai(t *testing.T) {
	err := fmt.Errorf("Leazone : %w", &url.Error{Op: "Get", URL: "https://x", Err: &net.OpError{Op: "dial", Net: "tcp", Err: delai{}}})
	if m := Motif(err); m != MotifInjoignable {
		t.Errorf("motif %q", m)
	}
}

type delai struct{}

func (delai) Error() string   { return "i/o timeout" }
func (delai) Timeout() bool   { return true }
func (delai) Temporary() bool { return true }
