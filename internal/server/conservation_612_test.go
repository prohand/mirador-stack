// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/server/config"
)

// blocsAnciens écrit un bloc de mesures par âge (en jours) dans chaque base.
func blocsAnciens(t *testing.T, metriques string, ages map[string][]int) {
	t.Helper()
	for base, jours := range ages {
		for _, j := range jours {
			w, err := tsdb.NewBlockWriter(slog.New(slog.DiscardHandler), filepath.Join(metriques, base), 2*3600*1000)
			if err != nil {
				t.Fatal(err)
			}
			a := w.Appender(t.Context())
			if _, err := a.Append(0, labels.FromStrings("__name__", "essai"), time.Now().AddDate(0, 0, -j).UnixMilli(), 1); err != nil {
				t.Fatal(err)
			}
			if err := a.Commit(); err != nil {
				t.Fatal(err)
			}
			if _, err := w.Flush(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// Un redémarrage garde l'historique plus long que les durées par défaut
// (SPEC § 612) : réglage de 90 j et 730 j, puis réglage illisible.
func TestRedemarrageGardeHistorique(t *testing.T) {
	for nom, reglage := range map[string]string{
		"réglé":        `{"brut":"90d","agrege":"730d","logs":"365d","audit":"365d","historique":"180d"}`,
		"champ récent": `{"brut":"90d","agrege":"730d","logs":"365d","audit":"365d","historique":"180d","plus_tard":1}`,
		"illisible":    `{"brut":`,
	} {
		t.Run(nom, func(t *testing.T) {
			dir := t.TempDir()
			cleF := filepath.Join(dir, "cle")
			if err := os.WriteFile(cleF, []byte("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=\n"), 0o400); err != nil {
				t.Fatal(err)
			}
			cfg := config.Defaut()
			cfg.EcouteAgents, cfg.EcouteInterface = portLibre(t), portLibre(t)
			cfg.Donnees, cfg.FichierCle = filepath.Join(dir, "donnees"), cleF
			demarrer := func() *Serveur {
				s, err := Demarrer(t.Context(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
				if err != nil {
					t.Fatal(err)
				}
				return s
			}
			s := demarrer()
			_, err := s.db.Exec(`INSERT OR REPLACE INTO reglages(cle, valeur, modifie_le) VALUES ('conservation', ?, 1)`, reglage)
			s.Arreter()
			if err != nil {
				t.Fatal(err)
			}
			blocsAnciens(t, filepath.Join(cfg.Donnees, "metriques"), map[string][]int{"brut": {60, 1}, "agrege": {300, 1}})
			s = demarrer()
			defer s.Arreter()
			_, brut, agrege := s.met.Etat()
			if age := time.Since(time.UnixMilli(brut)); age < 59*24*time.Hour {
				t.Errorf("mesures détaillées de 60 j effacées : la plus ancienne a %s", age)
			}
			if age := time.Since(time.UnixMilli(agrege)); age < 299*24*time.Hour {
				t.Errorf("moyennes de 300 j effacées : la plus ancienne a %s", age)
			}
		})
	}
}
