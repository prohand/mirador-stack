// SPDX-License-Identifier: GPL-3.0-or-later

package collecteur

import (
	"io"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"mirador-stack/internal/agent/envoi"
	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/server/ingestion"
)

func lotDe(nom string, valeur float64, equipement string) *metrics.Batch {
	b := metrics.NewBatch(1, []metrics.Label{metrics.L("instance", equipement)})
	b.Reset(time.Now().UnixMilli())
	b.Add(nom, valeur)
	return b
}

// SPEC § 469 : les relevés proches partent dans une seule requête, sans en
// perdre ; une panne ou « Vérifier maintenant » n'attend pas.
func TestGroupe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := envoi.NewFile(1 << 20)
		g := NouveauGroupe(f, slog.New(slog.NewTextHandler(io.Discard, nil)))
		attendus := func(quoi string, lots int) {
			t.Helper()
			synctest.Wait()
			if n, _, _ := f.Etat(); n != lots {
				t.Errorf("%s : %d requêtes, %d attendues", quoi, n, lots)
			}
		}
		for i := range 20 {
			g.Envoyer(lotDe("up", 1, "sw"+strconv.Itoa(i)))
			time.Sleep(100 * time.Millisecond)
		}
		attendus("en attente", 0)
		time.Sleep(4 * time.Second)
		attendus("après 5 s", 1)
		series, ignorees, err := ingestion.DecoderRemoteWrite(f.Premier(), ingestion.LimitesDecodageDefaut())
		if err != nil || ignorees != 0 || len(series) != 20 || series[0].Valeur("instance") != "sw0" || series[19].Valeur("instance") != "sw19" {
			t.Fatalf("%d séries, %d ignorées, %v", len(series), ignorees, err)
		}
		g.Envoyer(lotDe("up", 1, "a"))
		g.Envoyer(lotDe("mirador_sonde_succes", 0, "b")) // panne : part avec ce qui attendait
		attendus("panne", 2)
		time.Sleep(10 * time.Second)
		attendus("rien en double", 2)
		g.Presser()
		g.Envoyer(lotDe("mirador_sonde_succes", 1, "b"))
		attendus("Vérifier maintenant", 3)
		time.Sleep(time.Minute)
		g.Envoyer(lotDe("up", 1, "a"))
		g.Vider() // arrêt du collecteur
		g.Vider()
		attendus("arrêt", 4)
	})
}

// Gros relevés : jamais plus que la taille prévue dans une requête.
func TestGroupeBorne(t *testing.T) {
	f := envoi.NewFile(64 << 20)
	g := NouveauGroupe(f, slog.New(slog.NewTextHandler(io.Discard, nil)))
	total := 0
	for range 5 {
		b := metrics.NewBatch(2000, nil)
		b.Reset(1000)
		for i := range 2000 {
			b.Add("snmp_x", 1, metrics.L("nom", strings.Repeat("x", 100)+strconv.Itoa(i)))
		}
		total += b.Len()
		g.Envoyer(b)
	}
	g.Vider()
	lots, _, _ := f.Etat()
	vus := 0
	for lot := f.Premier(); lot != nil; lot = f.Premier() {
		s, _, err := ingestion.DecoderRemoteWrite(lot, ingestion.LimitesDecodageDefaut())
		if err != nil {
			t.Fatal(err)
		}
		vus += len(s)
		f.Retirer(lot)
	}
	if vus != total || lots < 2 {
		t.Errorf("%d séries sur %d, %d requêtes", vus, total, lots)
	}
}

// Coût d'un relevé d'une sonde, seul ou groupé.
func BenchmarkGroupe(b *testing.B) {
	f := envoi.NewFile(64 << 20)
	g := NouveauGroupe(f, slog.New(slog.NewTextHandler(io.Discard, nil)))
	lot := lotDe("up", 1, "sw")
	b.ReportAllocs()
	for b.Loop() {
		g.Envoyer(lot)
	}
}
