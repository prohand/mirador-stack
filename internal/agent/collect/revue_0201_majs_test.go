// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package collect

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mirador-stack/internal/agent/metrics"
)

// « apt update » fait pendant un calcul : il était oublié, la liste restait
// ancienne jusqu'à 6 h. Le calcul est refait 2 min après la fin du premier.
func TestChangementPendantUnCalcul(t *testing.T) {
	listes := filepath.Join(t.TempDir(), "lists")
	if err := os.WriteFile(listes, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now().Truncate(time.Second)
	_ = os.Chtimes(listes, t0.Add(-time.Hour), t0.Add(-time.Hour))
	horloge := t0
	lance, finir := make(chan bool, 4), make(chan bool)
	m := &MisesAJour{commande: "/bin/sh", listesApt: []string{listes}, periode: 6 * time.Hour, delai: time.Minute,
		maintenant: func() time.Time { return horloge }, dpkg: journalDpkg{chemin: filepath.Join(t.TempDir(), "absent")},
		analyser: lireMisesAJour, lancer: func(context.Context) ([]byte, error) { lance <- true; <-finir; return nil, nil }}
	passage := func() {
		if err := m.Collecter(metrics.NewBatch(16, nil)); err != nil {
			t.Fatal(err)
		}
	}
	passage()
	<-lance
	_ = os.Chtimes(listes, t0.Add(time.Second), t0.Add(time.Second)) // apt update
	passage()                                                        // vu pendant le calcul
	finir <- true
	for fini := false; !fini; time.Sleep(time.Millisecond) {
		m.mu.Lock()
		fini = !m.enCours
		m.mu.Unlock()
	}
	passage()
	horloge = t0.Add(3 * time.Minute)
	passage()
	select {
	case <-lance:
		close(finir)
	case <-time.After(2 * time.Second):
		t.Fatal("calcul pas refait après « apt update »")
	}
}
