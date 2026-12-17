// SPDX-License-Identifier: GPL-3.0-or-later

package majserveur

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Revue du 16/12 (SPEC § 230) : les -wal/-shm créés vides par le service
// (root) prennent le propriétaire de la base, sinon le serveur (non root)
// ne peut plus écrire après un retour en arrière.
func TestMemeProprietaire(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("changer de propriétaire demande root")
	}
	d := t.TempDir()
	base, wal := filepath.Join(d, "mirador.db"), filepath.Join(d, "mirador.db-wal")
	for _, f := range []string{base, wal} {
		if err := os.WriteFile(f, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chown(base, 65532, 65532); err != nil {
		t.Fatal(err)
	}
	if err := memeProprietaire(base, wal); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(wal)
	if err != nil {
		t.Fatal(err)
	}
	if st := fi.Sys().(*syscall.Stat_t); st.Uid != 65532 || st.Gid != 65532 {
		t.Fatalf("propriétaire du -wal : %d:%d", st.Uid, st.Gid)
	}
}
