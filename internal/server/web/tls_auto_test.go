// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"log/slog"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TLS automatique (SPEC § 167), sans réseau : un certificat déjà présent dans
// le dossier est servi pour le nom déclaré ; un autre nom est refusé sans
// aucune demande à l'autorité ; le défi TLS-ALPN-01 est annoncé.
func TestTLSAuto(t *testing.T) {
	dossier := t.TempDir()
	cle, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	modele := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "mirador.example.org"},
		DNSNames:     []string{"mirador.example.org"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(365 * 24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, modele, modele, &cle.PublicKey, cle)
	if err != nil {
		t.Fatal(err)
	}
	cleDER, err := x509.MarshalECPrivateKey(cle)
	if err != nil {
		t.Fatal(err)
	}
	// Format du cache d'autocert : clé privée puis certificats, en PEM.
	contenu := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: cleDER})
	contenu = append(contenu, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	if err := os.WriteFile(filepath.Join(dossier, "mirador.example.org"), contenu, 0o600); err != nil {
		t.Fatal(err)
	}

	var journal bytes.Buffer
	opt := Options{
		TLSAuto:      []string{"mirador.example.org", "absent.example.org"},
		TLSAutoCache: dossier,
		// Annuaire injoignable : le test ne doit jamais sortir sur le réseau.
		TLSAutoAnnuaire: "https://127.0.0.1:1/directory",
		Journal:         slog.New(slog.NewTextHandler(&journal, nil)),
	}
	if !opt.tlsActif() {
		t.Fatal("TLS automatique non vu comme actif")
	}
	cfg := configTLSAuto(opt)
	// Versions (TLS 1.3 seul par défaut) : choisirTLS12, voir tls12_test.go.
	if !slices.Contains(cfg.NextProtos, "acme-tls/1") {
		t.Errorf("configuration TLS : protocoles %v", cfg.NextProtos)
	}
	hello := func(nom string) *tls.ClientHelloInfo {
		return &tls.ClientHelloInfo{ServerName: nom, SupportedCurves: []tls.CurveID{tls.CurveP256},
			SignatureSchemes: []tls.SignatureScheme{tls.ECDSAWithP256AndSHA256},
			CipherSuites:     []uint16{tls.TLS_AES_128_GCM_SHA256, tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256}, SupportedVersions: []uint16{tls.VersionTLS13}}
	}
	c, err := cfg.GetCertificate(hello("mirador.example.org"))
	if err != nil || c == nil || c.Leaf == nil || c.Leaf.Subject.CommonName != "mirador.example.org" {
		t.Fatalf("certificat du nom déclaré : %v, %v", c, err)
	}
	if _, err := cfg.GetCertificate(hello("autre.example.org")); err == nil {
		t.Error("nom non déclaré : aurait dû être refusé")
	}
	if journal.Len() != 0 {
		t.Errorf("nom non déclaré : rien ne doit être journalisé (%s)", journal.String())
	}
	// Nom déclaré sans certificat, autorité injoignable : erreur journalisée.
	if _, err := cfg.GetCertificate(hello("absent.example.org")); err == nil {
		t.Error("certificat sans autorité joignable : erreur attendue")
	}
	if !strings.Contains(journal.String(), "certificat TLS automatique indisponible") {
		t.Errorf("échec non journalisé : %q", journal.String())
	}
	// Mêmes réglages pour les deux écoutes : l'interface ne passe pas par
	// le filtre « seulement nginx » quand le TLS est fait ici.
	s := Nouveau(opt)
	if s.agents.TLSConfig.GetCertificate == nil || s.iface.TLSConfig.GetCertificate == nil {
		t.Error("écoutes sans certificat automatique")
	}
}
