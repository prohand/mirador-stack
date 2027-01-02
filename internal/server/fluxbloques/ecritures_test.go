// SPDX-License-Identifier: GPL-3.0-or-later

package fluxbloques

import (
	"context"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Deux écritures croisées (SPEC § 625) : une page écrit l'heure en cours et attend
// la base, l'heure finit, la boucle l'écrit à son tour. Le total reste le bon.
func TestEcrituresCroisees(t *testing.T) {
	ctx := context.Background()
	h := &horloge{t: time.Date(2026, 12, 28, 10, 59, 59, 0, time.UTC)}
	m := ouvrir(t, filepath.Join(t.TempDir(), "flux.db"), h)
	var heure atomic.Int64
	heure.Store(h.t.Unix())
	lues := make(chan struct{}, 10)
	m.opt.Maintenant = func() time.Time {
		lues <- struct{}{}
		return time.Unix(heure.Load(), 0)
	}
	m.Recevoir("fw", flux("203.0.113.7", "tcp", 22, 10), h.t)
	occupee, err := m.opt.DB.BeginTx(ctx, nil) // la base est prise par une autre écriture
	if err != nil {
		t.Fatal(err)
	}
	vider := func() {
		for len(lues) > 0 {
			<-lues
		}
	}
	vider()
	var attente sync.WaitGroup
	attente.Go(func() { m.Ecrire(ctx, true) })
	<-lues
	time.Sleep(50 * time.Millisecond) // sa copie (10) est faite
	m.Recevoir("fw", flux("203.0.113.7", "tcp", 22, 90), h.t)
	vider()
	heure.Add(2) // 11:00:01
	attente.Go(func() { m.Ecrire(ctx, false) })
	select {
	case <-lues:
		t.Error("deuxième écriture commencée pendant la première")
	case <-time.After(200 * time.Millisecond):
	}
	if err := occupee.Rollback(); err != nil {
		t.Fatal(err)
	}
	attente.Wait()
	n := 0
	if err := m.opt.DB.QueryRow(`SELECT COALESCE(SUM(n), 0) FROM heures WHERE genre = ?`, gTotal).Scan(&n); err != nil || n != 100 {
		t.Errorf("heure finie : %d blocages (100 attendus), %v", n, err)
	}
}
