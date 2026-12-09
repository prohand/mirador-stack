// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

// certificatEssai : certificat ECDSA autosigné pour 127.0.0.1.
func certificatEssai(t *testing.T) tls.Certificate {
	t.Helper()
	cle, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	modele := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "essai"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}}
	der, err := x509.CreateCertificate(rand.Reader, modele, modele, &cle.PublicKey, cle)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: cle}
}

// poigneeDeMain : version négociée par un client limité à max (0 si refus).
func poigneeDeMain(t *testing.T, cfg *tls.Config, max uint16, suites []uint16) uint16 {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		_ = tls.Server(c, cfg).Handshake()
	}()
	c, err := tls.Dial("tcp", ln.Addr().String(), &tls.Config{InsecureSkipVerify: true, MaxVersion: max, CipherSuites: suites}) // #nosec G402 -- certificat d'essai autosigné
	if err != nil {
		return 0
	}
	defer c.Close()
	return c.ConnectionState().Version
}

// MIRADOR_TLS_12 (SPEC § 168) : TLS 1.2 refusé par défaut ; accepté avec
// l'option, seulement avec ECDHE + AEAD ; TLS 1.3 toujours préféré.
func TestOptionTLS12(t *testing.T) {
	ok := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	cert := certificatEssai(t)
	pour := func(tls12 bool) *tls.Config {
		s := Nouveau(Options{EcouteAgents: "127.0.0.1:0", EcouteInterface: "127.0.0.1:1", TLSCertificat: "c.pem", TLSCle: "c.key",
			TLS12: tls12, Journal: journalMuet(), Agents: ok, Interface: ok})
		cfg := s.agents.TLSConfig.Clone()
		cfg.Certificates = []tls.Certificate{cert}
		if s.iface.TLSConfig.MinVersion != s.agents.TLSConfig.MinVersion {
			t.Fatal("les deux écoutes n'ont pas les mêmes versions")
		}
		return cfg
	}
	defaut := pour(false)
	if v := poigneeDeMain(t, defaut, tls.VersionTLS12, nil); v != 0 {
		t.Errorf("TLS 1.2 accepté par défaut (version %x)", v)
	}
	if v := poigneeDeMain(t, defaut, tls.VersionTLS13, nil); v != tls.VersionTLS13 {
		t.Errorf("TLS 1.3 : %x", v)
	}
	avec := pour(true)
	if v := poigneeDeMain(t, avec, tls.VersionTLS12, nil); v != tls.VersionTLS12 {
		t.Errorf("TLS 1.2 refusé avec l'option (%x)", v)
	}
	if v := poigneeDeMain(t, avec, tls.VersionTLS13, nil); v != tls.VersionTLS13 {
		t.Errorf("TLS 1.3 pas préféré avec l'option : %x", v)
	}
	// Suite sans ECDHE ni AEAD (échange RSA, CBC) : refusée.
	if v := poigneeDeMain(t, avec, tls.VersionTLS12, []uint16{tls.TLS_RSA_WITH_AES_128_CBC_SHA}); v != 0 {
		t.Error("suite faible acceptée")
	}
	if v := poigneeDeMain(t, avec, tls.VersionTLS11, nil); v != 0 {
		t.Error("TLS 1.1 accepté")
	}
}

// Réglage « Accepter TLS 1.2 » de l'interface (SPEC § 171) : lu à chaque
// connexion, sans redémarrage ; TLS 1.3 n'est jamais gêné.
func TestReglageTLS12AChaud(t *testing.T) {
	ok := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	var permis atomic.Bool
	s := Nouveau(Options{EcouteAgents: "127.0.0.1:0", EcouteInterface: "127.0.0.1:1", TLSCertificat: "c.pem", TLSCle: "c.key",
		TLS12Reglage: permis.Load, Journal: journalMuet(), Agents: ok, Interface: ok})
	for _, srv := range []*http.Server{s.agents, s.iface} {
		cfg := srv.TLSConfig.Clone()
		cfg.Certificates = []tls.Certificate{certificatEssai(t)}
		if v := poigneeDeMain(t, cfg, tls.VersionTLS12, nil); v != 0 {
			t.Errorf("TLS 1.2 accepté sans le réglage (%x)", v)
		}
		permis.Store(true)
		if v := poigneeDeMain(t, cfg, tls.VersionTLS12, nil); v != tls.VersionTLS12 {
			t.Errorf("TLS 1.2 refusé avec le réglage (%x)", v)
		}
		if v := poigneeDeMain(t, cfg, tls.VersionTLS13, nil); v != tls.VersionTLS13 {
			t.Errorf("TLS 1.3 pas préféré avec le réglage : %x", v)
		}
		permis.Store(false)
		if v := poigneeDeMain(t, cfg, tls.VersionTLS12, nil); v != 0 {
			t.Errorf("TLS 1.2 encore accepté après retrait du réglage (%x)", v)
		}
		if v := poigneeDeMain(t, cfg, tls.VersionTLS13, nil); v != tls.VersionTLS13 {
			t.Errorf("TLS 1.3 : %x", v)
		}
	}
}
