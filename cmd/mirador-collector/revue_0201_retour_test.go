// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"mirador-stack/internal/agent/distant"
	"mirador-stack/internal/agent/majagent"
	"mirador-stack/internal/protocole"
)

// Retour arrière avec un disque plein : la version précédente est remise, seul
// l'échec n'est pas noté. Le code doit être 0, sinon systemd ne relance pas
// le service. Un retour vraiment impossible rend toujours 1.
func TestRetourArriereEchecNonNote(t *testing.T) {
	defer func() { majagent.ProduitCourant, distant.Capacites = protocole.ProduitAgent, protocole.Capacites }()
	d := t.TempDir()
	for _, n := range []string{"mirador-collector-1.0.0", "mirador-collector-1.1.0"} {
		if err := os.WriteFile(filepath.Join(d, n), []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.Symlink("mirador-collector-1.1.0", filepath.Join(d, "current"))
	_ = os.WriteFile(filepath.Join(d, "essai.json"), []byte(`{"precedent":"mirador-collector-1.0.0","nouveau":"mirador-collector-1.1.0"}`), 0o600)
	if err := os.MkdirAll(filepath.Join(d, "echec.json", "x"), 0o755); err != nil { // écriture impossible
		t.Fatal(err)
	}
	if code := lancer([]string{"-retour-arriere", "-dossier-bin", d}, io.Discard, io.Discard); code != 0 {
		t.Errorf("code %d, 0 attendu", code)
	}
	if c, _ := os.Readlink(filepath.Join(d, "current")); c != "mirador-collector-1.0.0" {
		t.Errorf("version en service : %s", c)
	}
	if code := lancer([]string{"-retour-arriere", "-dossier-bin", t.TempDir()}, io.Discard, io.Discard); code != 1 {
		t.Errorf("sans version précédente : code %d, 1 attendu", code)
	}
}
