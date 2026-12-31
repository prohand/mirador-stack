// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"crypto/tls"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mirador-stack/internal/agent/envoi"
	"mirador-stack/internal/protocole"
)

// SPEC § 575 : l'agent et le serveur, avec leurs vrais réglages, choisissent un
// échange de clés post-quantique. Échoue si un changement l'enlève.
func TestLiaisonPostQuantique(t *testing.T) {
	ok := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	cert := certificatEssai(t)
	for _, tls12 := range []bool{false, true} {
		s := Nouveau(Options{EcouteAgents: "127.0.0.1:0", EcouteInterface: "127.0.0.1:1", TLSCertificat: "c.pem", TLSCle: "c.key",
			TLS12: tls12, Journal: journalMuet(), Agents: ok, Interface: ok})
		for nom, srv := range map[string]*http.Server{"agents": s.agents, "interface": s.iface} {
			cfg := srv.TLSConfig.Clone()
			cfg.Certificates = []tls.Certificate{cert}
			client := envoi.TransportServeur().TLSClientConfig.Clone()
			client.InsecureSkipVerify = true // certificat d'essai
			a, b := net.Pipe()
			fini := make(chan struct{})
			go func() { defer close(fini); _ = tls.Server(b, cfg).Handshake(); _ = b.Close() }()
			c := tls.Client(a, client)
			if err := c.Handshake(); err != nil {
				t.Fatal(nom, tls12, err)
			}
			if e := c.ConnectionState(); !protocole.PostQuantique(e.CurveID) || e.Version != tls.VersionTLS13 {
				t.Errorf("%s (TLS 1.2 permis : %v) : %s, version %x", nom, tls12, e.CurveID, e.Version)
			}
			_ = a.Close()
			<-fini
		}
	}
}

// Aucun réglage du projet ne retire l'échange post-quantique, que Go propose
// de lui-même : ni liste d'échanges, ni option GODEBUG.
func TestRienNeRetireLePostQuantique(t *testing.T) {
	racine := "../../.."
	vus := 0
	err := filepath.WalkDir(racine, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n := d.Name(); n == "docs" || n == "node_modules" || strings.HasPrefix(n, ".git") && n != ".github" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(p, "_test.go") || strings.HasSuffix(p, ".md") {
			return nil
		}
		if i, err := d.Info(); err != nil || i.Size() > 2<<20 {
			return err
		}
		brut, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		vus++
		for _, mot := range []string{"CurvePreferences", "tlsmlkem", "tlssecpmlkem", "KeyExchanges"} {
			if strings.Contains(string(brut), mot) {
				t.Errorf("%s : « %s » peut retirer l'échange post-quantique (SPEC § 575)", p, mot)
			}
		}
		return nil
	})
	if err != nil || vus < 500 {
		t.Fatal(vus, "fichiers lus :", err)
	}
}
