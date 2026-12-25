// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"testing"
	"time"

	"mirador-stack/internal/server/taches"
)

// Revue du 25/12, n° 66 : l'échéance suit le fuseau réglé dans l'interface.
func TestEcheanceTacheFuseauInterface(t *testing.T) {
	ancien := fuseau.Load()
	defer fuseau.Store(ancien)
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	fin := time.Date(2026, 10, 24, 3, 30, 0, 0, paris)
	for l, veut := range map[*time.Location]time.Duration{paris: 25 * time.Hour, time.UTC: 24 * time.Hour} {
		fuseau.Store(l)
		if d := taches.Echeance(taches.Tache{Periode: 24 * time.Hour}, taches.Releve{Fin: fin}).Sub(fin); d != veut {
			t.Errorf("%s : %s, attendu %s", l, d, veut)
		}
		if p, _ := prochaineTache(taches.Releve{Fin: fin}, 24*time.Hour); p.Sub(fin) != veut {
			t.Errorf("%s : prochaine après %s", l, p.Sub(fin))
		}
	}
}
