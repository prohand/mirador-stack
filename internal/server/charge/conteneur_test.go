// SPDX-License-Identifier: GPL-3.0-or-later

package charge

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLireMemoireConteneur(t *testing.T) {
	avant := dossierCgroup
	defer func() { dossierCgroup = avant }()
	dossierCgroup = t.TempDir()
	if _, ok := LireMemoireConteneur(); ok {
		t.Error("lu hors conteneur")
	}
	for nom, v := range map[string]string{"memory.current": "1000000\n", "memory.stat": "anon 600000\nfile 300000\ninactive_file 100000\nactive_file 150000\nworkingset_refault_file 7\nabime\n"} {
		if err := os.WriteFile(filepath.Join(dossierCgroup, nom), []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m, ok := LireMemoireConteneur()
	if !ok || m != (MemoireConteneur{Utilisee: 1000000, Fichiers: 250000, Relectures: 7 * int64(os.Getpagesize())}) {
		t.Errorf("%v %+v", ok, m)
	}
}
