// SPDX-License-Identifier: GPL-3.0-or-later

package agent

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"mirador-stack/internal/agent/collect"
	"mirador-stack/internal/agent/metrics"
)

// collecteurCompte : collecteur factice qui compte ses passages.
type collecteurCompte struct {
	nom  string
	lent bool
	n    atomic.Int32
}

func (c *collecteurCompte) Nom() string                    { return c.nom }
func (c *collecteurCompte) Lent() bool                     { return c.lent }
func (c *collecteurCompte) Collecter(*metrics.Batch) error { c.n.Add(1); return nil }

// Conteneur vu en direct (SPEC § 185) : le relevé urgent lit Docker
// (collecteur lent) seulement après ReveillerDocker ; deux relevés urgents
// peuvent se suivre à 5 s (et non plus un par intervalle).
func TestReveillerDocker(t *testing.T) {
	ancien := espaceUrgent
	espaceUrgent = 100 * time.Millisecond
	t.Cleanup(func() { espaceUrgent = ancien })
	cfg := cfgTest("http://127.0.0.1:1/")
	cfg.Intervalle, cfg.IntervalleLent = time.Hour, time.Hour
	rapide, docker := &collecteurCompte{nom: "cpu"}, &collecteurCompte{nom: "docker", lent: true}
	a := NouveauAvec(cfg, "x", journalMuet(), Options{Collecteurs: []collect.Collecteur{rapide, docker}, Job: "node"})
	ctx, arreter := context.WithCancel(context.Background())
	defer arreter()
	go a.Tourner(ctx)
	attendre := func(c *collecteurCompte, n int32) {
		t.Helper()
		for fin := time.Now().Add(2 * time.Second); time.Now().Before(fin); time.Sleep(10 * time.Millisecond) {
			if c.n.Load() >= n {
				return
			}
		}
		t.Fatalf("%s : %d passage(s), %d attendus", c.nom, c.n.Load(), n)
	}
	attendre(docker, 1) // premier relevé : complet
	attendre(rapide, 1)
	a.Reveiller() // panne systemd : pas Docker
	attendre(rapide, 2)
	time.Sleep(50 * time.Millisecond)
	if docker.n.Load() != 1 {
		t.Errorf("Docker lu sans événement Docker : %d", docker.n.Load())
	}
	a.ReveillerDocker() // moins d'une heure après : relevé urgent quand même
	attendre(docker, 2)
	attendre(rapide, 3)
}
