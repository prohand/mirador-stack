// SPDX-License-Identifier: GPL-3.0-or-later

//go:build unix

package agent

import (
	"os"
	"testing"
	"time"
)

// Revue du 16/12, SPEC § 230.3 : mémoire de l'agent illisible (FreeBSD
// sans /proc/self/statm) : la série n'est pas envoyée (avant : 0 octet).
func TestMemoireIllisibleNonEnvoyee(t *testing.T) {
	compter := func(racineProc string) int {
		cfg := cfgTest("http://127.0.0.1:1/")
		cfg.RacineProc = racineProc
		cfg.RacineSys = t.TempDir()
		a := Nouveau(cfg, "jeton-de-test-0123456789", journalMuet())
		b := a.Remplir(time.Now(), false)
		n := 0
		for _, s := range b.Samples {
			if s.Name == "mirador_agent_resident_memory_bytes" {
				if s.Value <= 0 {
					t.Errorf("%s : mémoire %v", racineProc, s.Value)
				}
				n++
			}
		}
		return n
	}
	if n := compter(t.TempDir()); n != 0 {
		t.Errorf("statm absent : %d point(s) envoyé(s)", n)
	}
	if n := compter("/proc"); n != 1 && existe("/proc/self/statm") {
		t.Errorf("statm lisible : %d point(s)", n)
	}
}

func existe(chemin string) bool {
	_, err := os.Stat(chemin)
	return err == nil
}
