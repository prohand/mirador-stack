// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/config"
	"mirador-stack/internal/server/stockage"
	"mirador-stack/internal/server/stockage/metriques"
)

// Revue du 29/11 (S3) : le serveur ne voyait pas qu'il n'écrivait plus.
// /sante répond 503 après 3 min d'écritures en échec, et les compteurs
// sont dans les métriques internes.
func TestRevueSanteStockage(t *testing.T) {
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

	client := &http.Client{Timeout: 3 * time.Second}
	sante := func() (int, string) {
		t.Helper()
		resp, err := client.Get("http://" + cfg.EcouteInterface + "/sante")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var v map[string]string
		_ = json.NewDecoder(resp.Body).Decode(&v)
		return resp.StatusCode, v["etat"]
	}
	// Aucune réception, aucune écriture tentée : pas en panne.
	if code, etat := sante(); code != http.StatusOK {
		t.Fatalf("serveur au repos : %d %q", code, etat)
	}
	// Échec depuis 1 min : pas encore en panne (incident passager).
	s.jx.Sante.Echec(time.Now().Add(-time.Minute))
	if code, _ := sante(); code != http.StatusOK {
		t.Fatalf("panne déclarée après 1 min : %d", code)
	}
	// Échecs continus depuis 4 min : 503 avec la raison.
	s.jx.Sante.Reussite(time.Now())
	s.jx.Sante.Echec(time.Now().Add(-4 * time.Minute))
	code, etat := sante()
	if code != http.StatusServiceUnavailable || !strings.Contains(etat, "logs") {
		t.Fatalf("panne non signalée : %d %q", code, etat)
	}
	if raison := s.panneStockage(time.Now()); !strings.Contains(raison, "écriture des logs en échec depuis 4 min") {
		t.Errorf("raison : %q", raison)
	}
	// Une écriture réussit : fin de la panne.
	s.jx.Sante.Reussite(time.Now())
	if code, _ := sante(); code != http.StatusOK {
		t.Fatalf("panne encore signalée après une écriture réussie : %d", code)
	}

	// Métriques internes.
	s.ing.Compteurs.Refus503.Add(2)
	(&interne{s: s}).tour(ctx, time.Now())
	lim := metriques.LimitesLecture{MaxSeries: 100, MaxPoints: 1000}
	maintenant := time.Now()
	for nom, series := range map[string]int{"mirador_ecritures_echec_total": 2, "mirador_ingestion_refus_503_total": 1,
		"mirador_logs_blocs_abimes_total": 1, "mirador_logs_lignes_perdues_total": 1} {
		lire := func() ([]stockage.Serie, error) {
			return s.met.Lire(ctx, maintenant.Add(-time.Minute).UnixMilli(), maintenant.Add(time.Minute).UnixMilli(), lim,
				labels.MustNewMatcher(labels.MatchEqual, "__name__", nom))
		}
		ss, err := lire()
		// La boucle de fond écrit au même moment : une série peut se voir avant
		// ses points (écriture pas finie). On attend, 2 s au plus.
		for i := 0; i < 200 && slices.ContainsFunc(ss, func(x stockage.Serie) bool { return len(x.Points) == 0 }); i++ {
			time.Sleep(10 * time.Millisecond)
			ss, err = lire()
		}
		if err != nil || len(ss) != series {
			t.Fatalf("%s : %d séries (%d attendues), %v", nom, len(ss), series, err)
		}
		if nom == "mirador_ecritures_echec_total" {
			for _, x := range ss {
				// Dernier point : la boucle de fond a pu écrire un premier
				// point (0) juste au démarrage.
				v := x.Points[len(x.Points)-1].V
				if b := x.Valeur("base"); (b == "logs") != (v == 2) || (b != "logs" && b != "metriques") {
					t.Errorf("%s{base=%q} = %v", nom, b, v)
				}
			}
		}
		if v := ss[0].Points[len(ss[0].Points)-1].V; nom == "mirador_ingestion_refus_503_total" && v != 2 {
			t.Errorf("refus 503 : %v", v)
		}
	}
}
