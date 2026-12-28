// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/base"
)

// Une machine bavarde ne cache pas les traces des autres, ni ses propres
// traces graves (SPEC § 512).
func TestTracesParMachine(t *testing.T) {
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := base.Migrer(t.Context(), db, filepath.Join(t.TempDir(), "copies")); err != nil {
		t.Fatal(err)
	}
	s := &Serveur{db: db, journal: slog.New(slog.DiscardHandler)}
	lire := func(expr string) (l []alertes.Echantillon, _ error) {
		if strings.Contains(expr, "mirador_programme_suspect") {
			for i := range 300 {
				l = append(l, alertes.Echantillon{Valeur: 1, Etiquettes: labels.FromStrings("instance", "aaa", "motif", "efface", "chemin", fmt.Sprintf("/usr/bin/p%c%c", 'a'+i/26, 'a'+i%26))})
			}
			l = append(l, alertes.Echantillon{Valeur: 1, Etiquettes: labels.FromStrings("instance", "aaa", "motif", "tmp", "chemin", "/tmp/a")},
				alertes.Echantillon{Valeur: 1, Etiquettes: labels.FromStrings("instance", "web1", "motif", "tmp", "chemin", "/tmp/x")})
		}
		return l, nil
	}
	par, tmp := map[string]int{}, map[string]bool{}
	s.ajoutsTraces(t.Context(), lire, func(_ string, _ float64, etq ...string) {
		par[etq[1]]++
		tmp[etq[1]] = tmp[etq[1]] || etq[3] == "tmp"
	})
	if par["aaa"] != maxSeriesMachine || par["web1"] != 1 || !tmp["aaa"] || !tmp["web1"] {
		t.Errorf("séries %v, graves %v", par, tmp)
	}
}
