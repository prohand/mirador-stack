// SPDX-License-Identifier: GPL-3.0-or-later

package charge

import (
	"os"
	"path/filepath"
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
	runtime.GC() // sans nettoyage passé, la mémoire vivante vaut 0 (test lancé seul)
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

// SPEC § 239 : limite du conteneur lue (cgroup v2, v1, sans limite) et
// plafond conseillé (300 Mio → 230 Mio, la valeur qui tenait le 18/12).
func TestLimiteConteneur(t *testing.T) {
	if got := PlafondConseille(300 << 20); got != 230<<20 {
		t.Errorf("300 Mio : %d Mio, attendu 230", got>>20)
	}
	if got := PlafondConseille(512 << 20); got != 440<<20 {
		t.Errorf("512 Mio : %d Mio, attendu 440", got>>20)
	}
	if PlafondConseille(0) != 0 || PlafondConseille(32<<20) != 10<<20 {
		t.Error("petites limites")
	}
	avant := fichiersLimite
	defer func() { fichiersLimite = avant }()
	d := t.TempDir()
	for contenu, attendu := range map[string]int64{"314572800\n": 300 << 20, "max\n": 0, "9223372036854771712\n": 0} {
		f := filepath.Join(d, "memory.max")
		if err := os.WriteFile(f, []byte(contenu), 0o600); err != nil {
			t.Fatal(err)
		}
		fichiersLimite = []string{filepath.Join(d, "absent"), f}
		if got := LimiteConteneur(); got != attendu {
			t.Errorf("%q : %d, attendu %d", contenu, got, attendu)
		}
	}
	fichiersLimite = []string{filepath.Join(d, "absent")}
	if LimiteConteneur() != 0 {
		t.Error("hors conteneur : limite inventée")
	}
}
