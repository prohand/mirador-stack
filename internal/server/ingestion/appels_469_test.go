// SPDX-License-Identifier: GPL-3.0-or-later

package ingestion

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"mirador-stack/internal/agent/logs"
	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/agent/remotewrite"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/stockage/journaux"
)

// Coût des mêmes données en beaucoup de petites requêtes ou en une seule, par
// HTTPS et rangées sur disque (SPEC § 469). Le client est compté aussi.
func BenchmarkAppels(b *testing.B) {
	banc := func(b *testing.B) func(chemin, encodage string, corps []byte) {
		bc := nouveauBancB(b)
		jx, err := journaux.Ouvrir(journaux.Options{Dossier: b.TempDir()})
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() { _ = jx.Fermer() })
		bc.g.opt.Logs, bc.g.opt.Maintenant = jx, time.Now
		bc.g.lignes.Regler(1e12, 1e12)
		srv := httptest.NewUnstartedServer(bc.h)
		srv.EnableHTTP2 = true
		srv.StartTLS()
		b.Cleanup(srv.Close)
		return func(chemin, encodage string, corps []byte) {
			r, _ := http.NewRequest(http.MethodPost, srv.URL+chemin, bytes.NewReader(corps))
			r.Header.Set("Authorization", "Bearer "+tokenPC)
			r.Header.Set("Content-Encoding", encodage)
			r.Header.Set(protocole.EnteteHeure, fmt.Sprint(time.Now().UnixMilli()))
			rep, err := srv.Client().Do(r)
			if err != nil {
				b.Fatal(err)
			}
			_, _ = io.Copy(io.Discard, rep.Body)
			rep.Body.Close()
			if rep.StatusCode != http.StatusNoContent {
				b.Fatal(rep.Status)
			}
			bc.mem.Series = bc.mem.Series[:0]
		}
	}
	// 10 s de logs d'une machine : une ligne du journal et une de Docker par
	// seconde ; avant, 5 fois 2 requêtes ; maintenant, une.
	for _, x := range []struct {
		nom           string
		tours, lignes int
		ensemble      bool
	}{{"logs/10-requetes", 5, 2, false}, {"logs/1-requete", 1, 10, true}} {
		b.Run(x.nom, func(b *testing.B) {
			envoyer := banc(b)
			lots := [2]*logs.Lot{logs.NewLot("pc", "journal", "", "", 1<<20), logs.NewLot("pc", "docker", "", "", 1<<20)}
			b.ReportAllocs()
			for b.Loop() {
				for range x.tours {
					var corps [2][]byte
					for i, l := range lots {
						for k := range x.lignes {
							l.Ajouter(time.Now(), fmt.Sprintf("GET /page/%d 200 12 ms", k), logs.Champs{{"unit", "app.service"}, {"level", "info"}})
						}
						corps[i], _ = l.Vider()
					}
					if x.ensemble {
						envoyer(protocole.CheminLogs, "gzip", append(corps[0], corps[1]...))
						continue
					}
					envoyer(protocole.CheminLogs, "gzip", corps[0])
					envoyer(protocole.CheminLogs, "gzip", corps[1])
				}
			}
		})
	}
	// Une minute de 50 sondes : 50 requêtes, ou une.
	for _, ensemble := range []bool{false, true} {
		b.Run(map[bool]string{false: "sondes/50-requetes", true: "sondes/1-requete"}[ensemble], func(b *testing.B) {
			envoyer := banc(b)
			var enc remotewrite.Encoder
			var brut []byte
			b.ReportAllocs()
			for b.Loop() {
				brut = brut[:0]
				for i := range 50 {
					l := metrics.NewBatch(5, []metrics.Label{metrics.L("job", "sondes"), metrics.L("sonde", fmt.Sprint("site", i))})
					l.Reset(time.Now().UnixMilli())
					for _, n := range []string{"mirador_sonde_succes", "mirador_sonde_duree_secondes", "mirador_sonde_lente", "mirador_sonde_echecs_suite"} {
						l.Add(n, 1)
					}
					if brut = remotewrite.AppendWriteRequest(brut, l); !ensemble {
						envoyer(protocole.CheminMetriques, "snappy", enc.Comprimer(nil, brut))
						brut = brut[:0]
					}
				}
				if ensemble {
					envoyer(protocole.CheminMetriques, "snappy", enc.Comprimer(nil, brut))
				}
			}
		})
	}
}
