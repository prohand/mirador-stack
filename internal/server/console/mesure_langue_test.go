// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"os"
	"runtime"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
)

// TestMesureLangue mesure ce que coûte l'anglais (SPEC § 159) : mémoire
// gardée par le catalogue et par le second jeu de gabarits, temps pour
// les construire. Lancé à la main : MESURE_LANGUE=1 go test -run
// TestMesureLangue -v ./internal/server/console/
func TestMesureLangue(t *testing.T) {
	if os.Getenv("MESURE_LANGUE") == "" {
		t.Skip("mesure à la main : MESURE_LANGUE=1")
	}
	tas := func() uint64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}

	avant := tas()
	debut := time.Now()
	n := len(i18n.Cles()) // charge le catalogue
	tCat := time.Since(debut)
	apresCat := tas()

	debut = time.Now()
	fr, err := chargerGabarits(i18n.FR)
	if err != nil {
		t.Fatal(err)
	}
	tFR := time.Since(debut)
	apresFR := tas()

	debut = time.Now()
	en, err := chargerGabarits(i18n.EN)
	if err != nil {
		t.Fatal(err)
	}
	tEN := time.Since(debut)
	apresEN := tas()

	debut = time.Now()
	_ = i18n.Message(i18n.EN, "12 règle(s) importée(s)") // compile les modèles
	tMod := time.Since(debut)
	apresMod := tas()

	t.Logf("modèles (clés avec %%d, %%s…) : %.2f Mio, %v", float64(apresMod-apresEN)/(1<<20), tMod)
	t.Logf("catalogue : %d clés, %.2f Mio, %v", n, float64(apresCat-avant)/(1<<20), tCat)
	t.Logf("gabarits FR : %.2f Mio, %v", float64(apresFR-apresCat)/(1<<20), tFR)
	t.Logf("gabarits EN : %.2f Mio, %v", float64(apresEN-apresFR)/(1<<20), tEN)
	runtime.KeepAlive(fr)
	runtime.KeepAlive(en)
}
