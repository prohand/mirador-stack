// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
)

// Plusieurs exclusions demandées au même moment : toutes gardées.
func TestExclusionsEnMemeTemps(t *testing.T) {
	ctx, db, t0 := context.Background(), baseTest(t), time.Unix(1_798_900_000, 0)
	const n = 20
	var g sync.WaitGroup
	for i := range n {
		g.Go(func() {
			if err := ExclureInvite(ctx, db, InviteExclu{Machine: "pve1", ID: fmt.Sprint(100 + i), Qui: "test"}, t0); err != nil {
				t.Error(err)
			}
		})
		g.Go(func() {
			if err := ReglerSauf(ctx, db, fmt.Sprintf("Regle%d", i), []string{"pc1"}, "test", t0); err != nil {
				t.Error(err)
			}
		})
	}
	g.Wait()
	l, err := LireInvitesExclus(ctx, db)
	if err != nil || len(l) != n {
		t.Errorf("%d VM exclues sur %d (%v)", len(l), n, err)
	}
	s, err := LireSauf(ctx, db)
	if err != nil || len(s) != n {
		t.Errorf("%d règles avec exclusion sur %d (%v)", len(s), n, err)
	}
	for _, x := range l[:min(len(l), n/2)] {
		g.Go(func() {
			if err := ReintegrerInvite(ctx, db, x.Machine, x.ID, "test", t0); err != nil {
				t.Error(err)
			}
		})
	}
	g.Wait()
	if l, err = LireInvitesExclus(ctx, db); err != nil || len(l) != n/2 {
		t.Errorf("%d VM exclues après le retour de %d (%v)", len(l), n/2, err)
	}
}
