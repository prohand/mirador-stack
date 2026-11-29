// SPDX-License-Identifier: GPL-3.0-or-later

package ingestion

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Revue du 29/11 (A4) : points écartés pour leur heure comptés par
// machine, une ligne au journal par machine toutes les 5 min au plus,
// entrée retirée quand la machine disparaît.
func TestPointsEcartesParMachine(t *testing.T) {
	var journal bytes.Buffer
	b := nouveauBanc(t, func(o *Options) { o.Journal = slog.New(slog.NewTextHandler(&journal, nil)) })
	vieux := reception.Add(-25 * time.Hour).UnixMilli()
	futur := reception.Add(time.Hour).UnixMilli()
	corps := pbRequete(pbSerie([][2]string{{"__name__", "node_load1"}},
		pbPoint(1, vieux), pbPoint(2, futur), pbPoint(3, futur), pbPoint(4, reception.UnixMilli())))
	if c := b.metriques(tokenPC, corps); c != http.StatusNoContent {
		t.Fatal(c)
	}
	if f, a := b.g.PointsEcartes(1); f != 2 || a != 1 {
		t.Fatalf("pc : %d futurs, %d anciens ; attendu 2 et 1", f, a)
	}
	if f, a := b.g.PointsEcartes(4); f != 0 || a != 0 {
		t.Errorf("autre machine : %d %d", f, a)
	}
	if n := strings.Count(journal.String(), "points écartés"); n != 1 || !strings.Contains(journal.String(), "machine=pc futur=2 ancien=1") {
		t.Fatalf("journal (%d lignes) : %s", n, journal.String())
	}
	// Moins de 5 min après : compté, pas de nouvelle ligne.
	b.heure = b.heure.Add(time.Minute)
	if c := b.metriques(tokenPC, corps); c != http.StatusNoContent {
		t.Fatal(c)
	}
	if f, a := b.g.PointsEcartes(1); f != 4 || a != 2 {
		t.Errorf("pc après 2 lots : %d %d", f, a)
	}
	if n := strings.Count(journal.String(), "points écartés"); n != 1 {
		t.Errorf("journal : %d lignes en moins de 5 min", n)
	}
	// 5 min après la première ligne : nouvelle ligne avec ce qui a été
	// écarté depuis (les 2 derniers lots).
	b.heure = b.heure.Add(5 * time.Minute)
	if c := b.metriques(tokenPC, corps); c != http.StatusNoContent {
		t.Fatal(c)
	}
	if n := strings.Count(journal.String(), "points écartés"); n != 2 || !strings.Contains(journal.String(), "machine=pc futur=4 ancien=2") {
		t.Errorf("journal après 5 min : %s", journal.String())
	}
	// Lot sans point écarté : chemin normal, aucune entrée créée.
	if c := b.metriques(tokenCollecteur, requeteSimple(b.heure.UnixMilli())); c != http.StatusNoContent {
		t.Fatal(c)
	}
	b.g.mu.Lock()
	entrees := len(b.g.ecartes)
	b.g.mu.Unlock()
	if entrees != 1 {
		t.Errorf("entrées : %d, attendu 1", entrees)
	}
	// Machine supprimée : entrée retirée.
	if _, err := b.db.Exec(`DELETE FROM machines WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	b.g.OublierMachines(context.Background())
	if f, a := b.g.PointsEcartes(1); f != 0 || a != 0 {
		t.Errorf("machine supprimée encore comptée : %d %d", f, a)
	}
}
