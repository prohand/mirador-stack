// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestOptionDiagnostic : « mirador-agent -diagnostic » lit la configuration,
// teste la liaison et sort en 1 quand elle est coupée (SPEC § 194).
func TestOptionDiagnostic(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	adresse := l.Addr().String()
	_ = l.Close() // plus rien n'écoute : TCP refusé
	d := t.TempDir()
	token := filepath.Join(d, "token")
	if err := os.WriteFile(token, []byte("token-de-test-assez-long-0123456789\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	conf := filepath.Join(d, "agent.conf")
	contenu := "MIRADOR_NOM=pc-01\nMIRADOR_SERVEUR=https://" + adresse + "\nMIRADOR_FICHIER_TOKEN=" + token +
		"\nMIRADOR_PROXY=direct\nMIRADOR_FICHIER_CONFIG_DISTANTE=" + filepath.Join(d, "distante.json") +
		"\nMIRADOR_DOSSIER_TAMPON=" + filepath.Join(d, "tampon") + "\n"
	if err := os.WriteFile(conf, []byte(contenu), 0o600); err != nil {
		t.Fatal(err)
	}
	var sortie, erreurs bytes.Buffer
	code := lancer([]string{"-config", conf, "-diagnostic"}, &sortie, &erreurs)
	if code != 1 || !strings.Contains(sortie.String(), "bloqué à l'étape « TCP »") {
		t.Errorf("code %d\n%s\n%s", code, sortie.String(), erreurs.String())
	}
	if strings.Contains(sortie.String(), "token-de-test") {
		t.Error("token affiché")
	}
}
