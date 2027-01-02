// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package collect

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/agent/racine"
)

// Une VM libvirt et un conteneur LXC du même nom sur un hôte : deux invités
// distincts. La VM garde son identifiant, et il ne change plus quand elle
// s'arrête.
func TestInvitesDuMemeNom(t *testing.T) {
	sys := t.TempDir()
	vm := `fs/cgroup/machine.slice/machine-qemu\x2d4\x2dweb.scope`
	ecrireArbre(t, sys, map[string]string{
		vm + `/memory.current`:                       "1000\n",
		`fs/cgroup/lxc.payload.web/memory.current`:   "5000\n",
		`fs/cgroup/lxc.payload.autre/memory.current`: "7000\n",
	})
	h := NewHyperviseurs(sys)
	passage := func() map[string]float64 {
		b := metrics.NewBatch(64, nil)
		if err := h.Collecter(b); err != nil {
			t.Fatal(err)
		}
		m := seriesLot(b)
		if len(m) != len(b.Samples) {
			t.Errorf("série envoyée deux fois : %d points, %d séries", len(b.Samples), len(m))
		}
		return m
	}
	verifier := func(m map[string]float64, attendu map[string]float64) {
		t.Helper()
		for k, v := range attendu {
			if m[k] != v {
				t.Errorf("%s = %v, attendu %v", k, m[k], v)
			}
		}
	}
	verifier(passage(), map[string]float64{"mirador_invite_memoire_octets{id=web}": 1000,
		"mirador_invite_memoire_octets{id=lxc:web}": 5000, "mirador_invite_memoire_octets{id=autre}": 7000})

	// VM arrêtée, connue de l'assistant root : même chose.
	if err := os.RemoveAll(filepath.Join(sys, vm)); err != nil {
		t.Fatal(err)
	}
	h.Racine = func() []racine.InviteHV { return []racine.InviteHV{{Plateforme: "libvirt", Nom: "web", Type: "vm"}} }
	m := passage()
	verifier(m, map[string]float64{"mirador_invite_en_marche{id=lxc:web}": 1})
	if v, ok := m["mirador_invite_en_marche{id=web}"]; !ok || v != 0 {
		t.Errorf("VM arrêtée : %v %v", v, ok)
	}
	// VM inconnue : le conteneur ne reprend pas son identifiant.
	h.Racine = nil
	verifier(passage(), map[string]float64{"mirador_invite_memoire_octets{id=lxc:web}": 5000})
}

// Un paquet installé pour deux architectures : une seule série par versions.
func TestPaquetDeuxArchitectures(t *testing.T) {
	d := filepath.Join(t.TempDir(), "dpkg.log")
	h := time.Now().Add(-5 * time.Hour).Truncate(time.Second)
	ligne := func(le time.Time, s string) string { return le.Format("2006-01-02 15:04:05") + " " + s + "\n" }
	journal := ligne(h, "upgrade libc6:amd64 2.36-9 2.36-10") + ligne(h.Add(2*time.Second), "upgrade libc6:i386 2.36-9 2.36-10") +
		ligne(h.Add(time.Minute), "upgrade bash:amd64 5.1 5.2")
	if err := os.WriteFile(d, []byte(journal), 0o600); err != nil {
		t.Fatal(err)
	}
	j := journalDpkg{chemin: d}
	j.lire(time.Now())
	if len(j.liste) != 2 || j.liste[0].nom != "libc6" || !j.liste[0].le.Equal(h) {
		t.Fatalf("liste : %+v", j.liste)
	}
	// Réinstallé plus tard dans les mêmes versions : la nouvelle heure compte.
	journal += ligne(h.Add(3*time.Hour), "upgrade libc6:amd64 2.36-9 2.36-10")
	if err := os.WriteFile(d, []byte(journal), 0o600); err != nil {
		t.Fatal(err)
	}
	if !j.lire(time.Now()) {
		t.Error("nouvelle installation pas vue")
	}
	if len(j.liste) != 2 || j.liste[1].nom != "libc6" || !j.liste[1].le.Equal(h.Add(3*time.Hour)) {
		t.Fatalf("liste : %+v", j.liste)
	}
}
