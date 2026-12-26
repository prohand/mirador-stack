// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package collect

import (
	"os"
	"path/filepath"
	"testing"
)

// SPEC § 391 : dans un conteneur, la charge n'est envoyée que si elle est la
// sienne (nombre de tâches de /proc/loadavg comparé à celui du cgroup).
func TestChargeConteneur(t *testing.T) {
	for _, c := range []struct {
		nom, charge, fichier, taches string
		conteneur, envoyee           bool
	}{
		{"machine", "3.10 2.05 1.98 2/845 6789\n", "", "", false, true},
		{"LXC, charge de l'hôte", "3.10 2.05 1.98 2/845 6789\n", "pids.current", "41\n", true, false},
		{"LXC avec lxcfs -l", "0.10 0.05 0.08 1/43 789\n", "pids.current", "41\n", true, true},
		{"gros LXC, charge de l'hôte", "9.10 8.05 7.98 2/1330 6789\n", "pids.current", "1000\n", true, false},
		{"cgroup v1", "0.10 0.05 0.08 1/43 789\n", "pids/pids.current", "41\n", true, true},
		{"nombre de tâches inconnu", "0.10 0.05 0.08 1/43 789\n", "", "", true, false},
		{"ligne coupée", "0.10 0.05 0.08\n", "pids.current", "41\n", true, false},
	} {
		proc, sys := t.TempDir(), t.TempDir()
		if err := os.WriteFile(filepath.Join(proc, "loadavg"), []byte(c.charge), 0o600); err != nil {
			t.Fatal(err)
		}
		if c.fichier != "" {
			f := filepath.Join(sys, "fs", "cgroup", c.fichier)
			if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(f, []byte(c.taches), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if got := collecter(t, NewCharge(proc, sys, c.conteneur)); (len(got) == 3) != c.envoyee || len(got)%3 != 0 {
			t.Errorf("%s : %v, envoyée attendu %v", c.nom, got, c.envoyee)
		}
	}
}

func BenchmarkChargeConteneur(b *testing.B) {
	proc, sys := b.TempDir(), b.TempDir()
	_ = os.WriteFile(filepath.Join(proc, "loadavg"), []byte("0.10 0.05 0.08 1/43 789\n"), 0o600)
	_ = os.MkdirAll(filepath.Join(sys, "fs", "cgroup"), 0o700)
	_ = os.WriteFile(filepath.Join(sys, "fs", "cgroup", "pids.current"), []byte("41\n"), 0o600)
	c := NewCharge(proc, sys, true)
	b.ReportAllocs()
	for b.Loop() {
		if c.deLHote() {
			b.Fatal("charge de l'hôte")
		}
	}
}
