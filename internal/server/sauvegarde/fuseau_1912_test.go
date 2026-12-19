// SPDX-License-Identifier: GPL-3.0-or-later

package sauvegarde

import (
	"io"
	"log/slog"
	"testing"
	"time"
)

// Revue du 19/12, SPEC § 245 : heure gardée dans son fuseau. Réglée à
// 03:45 heure de Paris, la sauvegarde part à 03:45 de Paris l'été comme
// l'hiver (01:45 UTC l'été ; avant, 02:45 UTC toute l'année, soit 04:45
// de Paris l'été).
func TestPlanificateurFuseau(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Skip("fuseaux absents")
	}
	src := preparer(t)
	maintenant := time.Date(2026, 7, 10, 1, 40, 0, 0, time.UTC) // 03:40 à Paris
	p := &Planificateur{Sources: src, Cle: cle, Version: "test", Journal: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Maintenant: func() time.Time { return maintenant }}
	if err := EcrireReglages(ctx, src.DB, Reglages{Actif: true, Heure: "03:45", Fuseau: "Europe/Paris", Conserver: 5}, "test", maintenant); err != nil {
		t.Fatal(err)
	}
	compter := func() int {
		var n int
		_ = src.DB.QueryRow(`SELECT count(*) FROM sauvegardes WHERE origine = 'planifiee'`).Scan(&n)
		return n
	}
	if err := p.Tour(ctx); err != nil || compter() != 0 {
		t.Fatalf("03:40 : %d, %v", compter(), err)
	}
	maintenant = time.Date(2026, 7, 10, 1, 46, 0, 0, time.UTC) // 03:46 à Paris
	if err := p.Tour(ctx); err != nil || compter() != 1 {
		t.Fatalf("03:46 : %d, %v", compter(), err)
	}
	if h := maintenant.In(paris).Format("15:04"); h != "03:46" {
		t.Fatalf("heure de Paris : %s", h)
	}
	// Fuseau inconnu : refusé.
	if err := (Reglages{Heure: "03:45", Fuseau: "Mars/Olympus", Conserver: 5}).Valider(); err == nil {
		t.Error("fuseau inconnu accepté")
	}
}
