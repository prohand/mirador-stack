// SPDX-License-Identifier: GPL-3.0-or-later

package sauvapi

import (
	"context"
	"testing"

	"mirador-stack/internal/agent/metrics"
)

// Mesure (SPEC § 257) : une lecture complète (jeton gardé) et ses séries,
// sur les faux serveurs des tests.
func BenchmarkLectureVeeam(b *testing.B) {
	t := &testing.T{}
	f := &faux{}
	cfg := fauxVeeam(t, f)
	defer f.srv.Close()
	c := nouveauClient(cfg)
	l := nouveauLecteur(c)
	dernier := ""
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tour(context.Background(), cfg, c, l, func(*metrics.Batch) {}, nil, &dernier)
	}
}

func BenchmarkLectureCommvault(b *testing.B) {
	t := &testing.T{}
	f := &faux{}
	cfg := fauxCommvault(t, f)
	defer f.srv.Close()
	c := nouveauClient(cfg)
	l := nouveauLecteur(c)
	dernier := ""
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tour(context.Background(), cfg, c, l, func(*metrics.Batch) {}, nil, &dernier)
	}
}
