// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package memfiches

import (
	"os"
	"path/filepath"
	"testing"
)

func ecrireTexte(t *testing.T, chemin, texte string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(chemin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(chemin, []byte(texte), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSuivi(t *testing.T) {
	base := t.TempDir()
	service := base + "/sys/fs/cgroup/system.slice/a.service/"
	if m := ouvrir(base); m.limite != 0 {
		t.Error("sans cgroup : aucune limite attendue")
	}
	ecrireTexte(t, base+"/proc/self/cgroup", "0::/system.slice/a.service\n")
	ecrireTexte(t, service+"memory.max", "max\n")
	if m := ouvrir(base); m.limite != 0 {
		t.Error("« max » : aucune limite attendue")
	}
	ecrireTexte(t, service+"memory.max", "104857600\n")
	ecrireTexte(t, service+"memory.current", "90000000\n")
	m := ouvrir(base)
	if m.limite != 100<<20 || nombre(m.fichier) != 90000000 {
		t.Fatalf("%+v", m)
	}
	for i, veut := range []int{0, 1, 2} { // contrôle dès le premier fichier
		if m.Fichier(); m.vus != veut {
			t.Errorf("fichier %d : compteur à %d, %d attendu", i+1, m.vus, veut)
		}
	}
	m.vus = pas - 1
	if m.Fichier(); m.vus != 0 {
		t.Errorf("contrôle attendu tous les %d fichiers", pas)
	}
	for _, c := range []struct{ utilise, veut int64 }{
		{74 << 20, 0},
		{80 << 20, 28 << 20}, // dépasse la limite de 8 Mio
		{99 << 20, 9 << 20},
		{101 << 20, 8 << 20},
	} {
		if n := aDemander(c.utilise, 100<<20); n != c.veut {
			t.Errorf("%d Mio utilisés : %d demandés, %d attendus", c.utilise>>20, n>>20, c.veut>>20)
		}
	}
}
