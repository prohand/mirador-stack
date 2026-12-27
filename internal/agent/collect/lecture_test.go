// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Lecture directe (SPEC § 451) : fichier entier même plus grand que le
// tampon, erreurs identiques à os.Open, taille bornée.
func TestLecteur(t *testing.T) {
	dir := t.TempDir()
	ecrire := func(nom string, b []byte) string {
		c := filepath.Join(dir, nom)
		if err := os.WriteFile(c, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return c
	}
	var l lecteur
	for _, n := range []int{0, 10, 16 << 10, 100_000} {
		want := bytes.Repeat([]byte("abcdefghij\n"), n/11+1)[:n]
		if b, err := l.lire(ecrire("f", want)); err != nil || !bytes.Equal(b, want) {
			t.Errorf("%d octets : %d lus, %v", n, len(b), err)
		}
	}
	absent := filepath.Join(dir, "absent")
	if _, err := l.lire(absent); !errors.Is(err, fs.ErrNotExist) || !os.IsNotExist(err) || !strings.Contains(err.Error(), absent) {
		t.Errorf("fichier absent : %v", err)
	}
	if _, err := l.lire(dir); err == nil {
		t.Error("dossier lu comme un fichier")
	}
	if _, err := l.lire(ecrire("gros", make([]byte, tailleMaxFichier+1<<20))); err == nil {
		t.Error("fichier trop gros accepté")
	}
}
