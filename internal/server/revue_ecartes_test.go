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

	"mirador-stack/internal/agent/envoi"
	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/agent/remotewrite"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/config"
	"mirador-stack/internal/server/ingestion"
	"mirador-stack/internal/server/stockage/metriques"
)

// Revue du 29/11 (A4) : des mesures datées dans le futur ou de plus de
// 24 h, écartées par l'ingestion, deviennent la série
// mirador_machine_points_ecartes_total{instance, raison} (lue par la règle
// PointsEcartes) au lieu de disparaître sans rien dire.
func TestRevuePointsEcartesDeBoutEnBout(t *testing.T) {
	dir := t.TempDir()
	cle := filepath.Join(dir, "cle")
	if err := os.WriteFile(cle, []byte("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=\n"), 0o400); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaut()
	cfg.EcouteAgents, cfg.EcouteInterface = portLibre(t), portLibre(t)
	cfg.Donnees, cfg.FichierCle = filepath.Join(dir, "donnees"), cle
	journal := slog.New(slog.NewTextHandler(io.Discard, nil))
	s, err := Demarrer(context.Background(), cfg, journal)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Arreter()
	const token = "token-de-test-points-ecartes-0123"
	e := ingestion.Empreinte(token)
	if _, err := s.db.Exec(`INSERT INTO machines(id, nom, statut, cree_le) VALUES (1, 'pc-horloge', 'approuvee', 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO tokens(machine_id, empreinte, cree_le) VALUES (1, ?, 1)`, e[:]); err != nil {
		t.Fatal(err)
	}
	// Un lot daté de 2 h dans le futur, un autre de 2 jours : l'en-tête
	// d'heure de l'expéditeur est juste, seuls les points sont faux.
	file := envoi.NewFile(1 << 20)
	var enc remotewrite.Encoder
	for _, quand := range []time.Time{time.Now().Add(2 * time.Hour), time.Now().Add(-48 * time.Hour)} {
		lot := metrics.NewBatch(1, []metrics.Label{metrics.L("instance", "pc-horloge"), metrics.L("job", "integrations/unix")})
		lot.Reset(quand.UnixMilli())
		lot.Add("node_load1", 1)
		file.Ajouter(enc.Encode(nil, lot))
	}
	ctx, annuler := context.WithTimeout(context.Background(), 10*time.Second)
	defer annuler()
	exp := envoi.NewExpediteur(file, envoi.Options{URL: "http://" + cfg.EcouteAgents + protocole.CheminMetriques, Token: token,
		Entetes: map[string]string{"Content-Type": "application/x-protobuf", "Content-Encoding": "snappy"}, Journal: journal})
	go exp.Tourner(ctx)
	for ctx.Err() == nil {
		if f, a := s.ing.PointsEcartes(1); f > 0 && a > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	annuler()
	if f, a := s.ing.PointsEcartes(1); f != 1 || a != 1 {
		t.Fatalf("points écartés : futur=%d ancien=%d", f, a)
	}

	(&interne{s: s}).tour(context.Background(), time.Now())
	maintenant := time.Now()
	series, err := s.met.Lire(context.Background(), maintenant.Add(-time.Minute).UnixMilli(), maintenant.Add(time.Minute).UnixMilli(),
		metriques.LimitesLecture{MaxSeries: 10, MaxPoints: 100},
		labels.MustNewMatcher(labels.MatchEqual, "__name__", "mirador_machine_points_ecartes_total"))
	if err != nil {
		t.Fatal(err)
	}
	vu := map[string]float64{}
	for _, x := range series {
		if x.Valeur("instance") != "pc-horloge" {
			t.Errorf("instance : %q", x.Valeur("instance"))
		}
		vu[x.Valeur("raison")] = x.Points[len(x.Points)-1].V
	}
	if vu["futur"] != 1 || vu["ancien"] != 1 || len(vu) != 2 {
		t.Fatalf("séries : %v", vu)
	}
}
