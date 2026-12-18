// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"os"
	"runtime/metrics"
	"sort"
	"testing"
)

// TestBancAllocParRegle : mémoire allouée par chaque règle, ramenée à la
// minute selon son rythme réel (SPEC § 237). Le ramasse-miettes coûte selon
// cette mémoire : elle désigne les règles à alléger.
func TestBancAllocParRegle(t *testing.T) {
	if os.Getenv("BANC_ALERTES") == "" {
		t.Skip("banc long : BANC_ALERTES=1")
	}
	ctx := context.Background()
	m, fin, _, _ := moteurBanc(t, 50)
	m.EvaluerTout(ctx, fin)
	s := []metrics.Sample{{Name: "/gc/heap/allocs:bytes"}}
	lire := func() uint64 { metrics.Read(s); return s[0].Value.Uint64() }
	type r struct {
		nom string
		mo  float64
		iv  float64
	}
	var l []r
	var total float64
	for nom, e := range m.regles {
		a := lire()
		m.evaluer(ctx, e, fin)
		mo := float64(lire()-a) / 1e6
		parMin := mo * 60 / e.intervalle.Seconds()
		total += parMin
		l = append(l, r{nom, mo, parMin})
	}
	sort.Slice(l, func(i, j int) bool { return l[i].iv > l[j].iv })
	t.Logf("total %.1f Mo alloués par minute", total)
	for _, x := range l[:15] {
		t.Logf("%-34s %6.2f Mo/éval  %6.2f Mo/min", x.nom, x.mo, x.iv)
	}
}
