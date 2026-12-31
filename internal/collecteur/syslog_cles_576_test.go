// SPDX-License-Identifier: GPL-3.0-or-later

package collecteur

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/collecteur/syslog"
)

// Collecteur d'avant (clé P-256, certificat valable) : il demande un
// certificat pour une clé P-384 et garde l'ancien en service jusque-là (SPEC § 576).
func TestPassageCleP384(t *testing.T) {
	dossier := t.TempDir()
	fichier := filepath.Join(dossier, "syslog.key")
	ancienne, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalECPrivateKey(ancienne)
	if err := os.WriteFile(fichier, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	const nom = "syslog.lan.exemple.org"
	csr, _ := syslog.DemandeCertificat(ancienne, nom)
	cfg := config.DefautCollecteur()
	cfg.Nom, cfg.URLLogs = "collecteur-lan", "https://mirador.exemple.invalid/api/agent/v1/logs"
	cfg.FichierConfigDistante = filepath.Join(dossier, "config-distante.json")
	cfg.Collecteur = config.Collecteur{Equipements: []string{"nas"}, Syslog: &config.Syslog{Ecoute: "192.168.1.10:6514", NomCertificat: nom,
		Emetteurs: []config.Emetteur{{Adresse: "192.168.1.20", Machine: "nas"}}, Certificat: signer(t, csr)}}
	// demarrer : taille de la clé demandée, et de celle du certificat servi.
	demarrer := func(cas string) (*Syslog, int, int) {
		t.Helper()
		s, err := NouveauSyslog(cfg, "token", slog.New(slog.NewTextHandler(io.Discard, nil)))
		if err != nil || s.serveur == nil {
			t.Fatalf("%s : écoute fermée (%v)", cas, err)
		}
		bloc, _ := pem.Decode([]byte(s.CSR))
		req, _ := x509.ParseCertificateRequest(bloc.Bytes)
		servi, _ := s.certs.Obtenir(nil)
		return s, req.PublicKey.(*ecdsa.PublicKey).Params().BitSize, servi.Leaf.PublicKey.(*ecdsa.PublicKey).Params().BitSize
	}
	s, demandee, servie := demarrer("avant")
	if demandee != 384 || servie != 256 {
		t.Fatalf("avant : demandée %d, servie %d", demandee, servie)
	}
	premiere, _, _ := demarrer("redémarrage")
	if cle(t, premiere.CSR) != cle(t, s.CSR) {
		t.Error("nouvelle clé changée à chaque démarrage")
	}
	cfg.Collecteur.Syslog.Certificat = signer(t, s.CSR)
	for _, cas := range []string{"certificat reçu", "démarrage suivant"} {
		if _, demandee, servie = demarrer(cas); demandee != 384 || servie != 384 {
			t.Errorf("%s : demandée %d, servie %d", cas, demandee, servie)
		}
	}
	if _, err := os.Stat(fichier + ".suivante"); !os.IsNotExist(err) {
		t.Error("ancien fichier de préparation encore là")
	}
}

func cle(t *testing.T, csrPEM string) string {
	t.Helper()
	bloc, _ := pem.Decode([]byte(csrPEM))
	req, err := x509.ParseCertificateRequest(bloc.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return string(req.RawSubjectPublicKeyInfo)
}
