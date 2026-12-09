// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package collect

import (
	"os"
	"path/filepath"
	"testing"

	"mirador-stack/internal/agent/metrics"
)

// Revue du 29/11 : suivi de connexions et descripteurs de fichiers, noms de
// node_exporter ; rien sans le module conntrack ; file-nr ignoré dans un
// conteneur (celui de l'hôte, SPEC § 125).
func TestNoyau(t *testing.T) {
	n := collecter(t, NewNoyau(procTest, false))
	verifier(t, n, map[string]float64{
		"node_nf_conntrack_entries":       1234,
		"node_nf_conntrack_entries_limit": 262144,
		"node_filefd_allocated":           3456,
		"node_filefd_maximum":             9223372036854775807,
	})
	if len(n) != 4 {
		t.Errorf("%d points, 4 attendus : %v", len(n), n)
	}
	// Conteneur : seulement le suivi de connexions (propre au conteneur).
	c := collecter(t, NewNoyau(procTest, true))
	if len(c) != 2 || c["node_nf_conntrack_entries"] != 1234 {
		t.Errorf("dans un conteneur : %v", c)
	}
	// Module conntrack absent : rien, sans erreur.
	vide := t.TempDir()
	if err := os.MkdirAll(filepath.Join(vide, "sys", "fs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vide, "sys", "fs", "file-nr"), []byte("10\t0\t100\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := collecter(t, NewNoyau(vide, false))
	if len(s) != 2 || s["node_filefd_allocated"] != 10 || s["node_filefd_maximum"] != 100 {
		t.Errorf("sans conntrack : %v", s)
	}
	// Rien du tout (autre système) : aucune erreur, aucun point.
	if r := collecter(t, NewNoyau(t.TempDir(), false)); len(r) != 0 {
		t.Errorf("sans fichiers : %v", r)
	}
}

// Lecture sobre : seules les ouvertures de fichiers allouent (os.Open, ~3
// petites allocations par fichier, comme les autres collecteurs).
func TestNoyauAllocations(t *testing.T) {
	n := NewNoyau(procTest, false)
	b := metrics.NewBatch(16, nil)
	_ = n.Collecter(b) // dimensionne le tampon
	allocs := testing.AllocsPerRun(50, func() {
		b.Reset(0)
		_ = n.Collecter(b)
	})
	if allocs > 9 { // 3 fichiers
		t.Errorf("%v allocations par cycle", allocs)
	}
}

// BenchmarkNoyau : coût d'un passage du collecteur « noyau » (vrai /proc).
func BenchmarkNoyau(b *testing.B) {
	n := NewNoyau("/proc", false)
	lot := metrics.NewBatch(16, nil)
	b.ReportAllocs()
	for b.Loop() {
		lot.Reset(0)
		_ = n.Collecter(lot)
	}
}
