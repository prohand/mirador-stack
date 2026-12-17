// SPDX-License-Identifier: GPL-3.0-or-later

package atomique

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestEcrire(t *testing.T) {
	d := t.TempDir()
	c := filepath.Join(d, "masques.json")
	for _, v := range []string{`{"a":1}`, `{}`} {
		if err := Ecrire(c, []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(c); string(b) != v {
			t.Errorf("contenu %q", b)
		}
	}
	if info, _ := os.Stat(c); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("droits %v", info.Mode().Perm())
	}
	if e, _ := os.ReadDir(d); len(e) != 1 {
		t.Errorf("fichiers restés : %v", e)
	}
	// Reste d'un arrêt brutal : retiré ; les autres fichiers non.
	_ = os.WriteFile(filepath.Join(d, ".masques.json.tmp-123"), []byte("x"), 0o600)
	_ = os.WriteFile(filepath.Join(d, "autre.tmp-1"), []byte("x"), 0o600)
	if n := Nettoyer(d); n != 1 {
		t.Errorf("nettoyés : %d", n)
	}
	if e, _ := os.ReadDir(d); len(e) != 2 {
		t.Errorf("restent : %v", e)
	}
	// Dossier absent : erreur, rien de créé.
	if err := Ecrire(filepath.Join(d, "absent", "x"), nil, 0o600); err == nil {
		t.Error("dossier absent accepté")
	}
}
