// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/config"
	"mirador-stack/internal/server/cyber"
	"mirador-stack/internal/server/stockage/metriques"
)

// « C'est moi » (SPEC § 606) : la série d'un changement reconnu n'est plus
// écrite, son alerte ne se rouvre donc pas. Les autres le sont toujours.
func TestChangementReconnuPlusEcrit(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	cle := filepath.Join(dir, "cle")
	if err := os.WriteFile(cle, []byte("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=\n"), 0o400); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaut()
	cfg.EcouteAgents, cfg.EcouteInterface = portLibre(t), portLibre(t)
	cfg.Donnees, cfg.FichierCle = filepath.Join(dir, "donnees"), cle
	s, err := Demarrer(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Arreter()
	t0 := time.Now()
	if _, err := s.db.Exec(`INSERT INTO changements(machine, le, type, detail, reconnu) VALUES
		('web1', ?1, 'compte', 'Compte créé : lea', 'web:admin'), ('web1', ?1, 'compte', 'Compte créé : max', ''),
		('web1', ?1, 'droits', 'lea ajouté au groupe sudo', '')`, t0.Add(-time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	(&interne{s: s}).tour(ctx, t0)
	series, err := s.met.Lire(ctx, t0.Add(-time.Minute).UnixMilli(), t0.Add(time.Minute).UnixMilli(), metriques.LimitesLecture{MaxSeries: 10, MaxPoints: 100},
		labels.MustNewMatcher(labels.MatchEqual, "__name__", cyber.MetriqueChangement))
	if err != nil || len(series) != 2 {
		t.Fatalf("séries : %d, %v (2 attendues)", len(series), err)
	}
	for _, x := range series {
		for _, l := range x.Labels {
			if l.Valeur == "Compte créé : lea" {
				t.Error("changement reconnu encore écrit")
			}
		}
	}
}
