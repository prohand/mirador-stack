// SPDX-License-Identifier: GPL-3.0-or-later

package charge

import (
	"runtime"
	"testing"
	"time"
)

func TestCompteurs(t *testing.T) {
	avant := Cumul(Logs)
	debut := time.Now().Add(-30 * time.Millisecond)
	Noter(Logs, debut)
	if d := Cumul(Logs) - avant; d < 30*time.Millisecond || d > time.Second {
		t.Errorf("logs : %s", d)
	}
	Noter(Partie(99), debut) // hors limites : ignoré
	// Du calcul et des allocations : le temps CPU et celui du ramasse-miettes avancent.
	cpu0 := CPUProcessus()
	x := 0
	for i := 0; i < 20_000_000; i++ {
		x += i % 7
	}
	for i := 0; i < 2000; i++ {
		_ = make([]byte, 64<<10)
	}
	runtime.GC()
	if CPUProcessus() <= cpu0 || x == 0 {
		t.Error("temps CPU du processus immobile")
	}
	if CPUGC() <= 0 {
		t.Error("temps du ramasse-miettes nul")
	}
	if len(Noms) != int(nbParties) || Noms[Interface] != "interface" {
		t.Error("noms des parties")
	}
}

// SPEC § 237 : état du ramasse-miettes lu, et plafond qui réduit la marge.
func TestMemoireGo(t *testing.T) {
	g := LireMemoireGo()
	if g.Vivant == 0 || g.Objectif == 0 || g.Plafond == 0 || g.Alloue == 0 {
		t.Fatalf("lecture incomplète : %+v", g)
	}
	cas := []struct {
		nom  string
		g    MemoireGo
		veut bool
	}{
		{"GOGC 50 seul : objectif = vivant × 1,5", MemoireGo{Vivant: 100, Objectif: 150, GOGC: 50}, false},
		{"plafond : marge réduite", MemoireGo{Vivant: 100, Objectif: 117, GOGC: 50}, true},
		{"GOGC éteint (off)", MemoireGo{Vivant: 100, Objectif: 117, GOGC: 0}, false},
		{"rien lu", MemoireGo{}, false},
	}
	for _, c := range cas {
		if got := c.g.PlafondDecide(); got != c.veut {
			t.Errorf("%s : %v", c.nom, got)
		}
	}
}
