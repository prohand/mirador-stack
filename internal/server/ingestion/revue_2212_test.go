// SPDX-License-Identifier: GPL-3.0-or-later

package ingestion

import (
	"fmt"
	"strings"
	"sync"
	"testing"
)

// Tampons de réception réutilisés (SPEC § 285) : ce qu'une requête a rendu ne
// change pas quand les suivantes, en parallèle, réutilisent ses tampons.
func TestTamponsReutilises(t *testing.T) {
	var g sync.WaitGroup
	for a := range 8 {
		g.Go(func() {
			for tour := range 50 {
				qui := fmt.Sprintf("agent-%d-%d", a, tour)
				var series [][]byte
				for i := range 30 {
					series = append(series, pbSerie([][2]string{{"__name__", "node_load1"}, {"instance", qui}, {"cpu", fmt.Sprint(i)}}, pbPoint(float64(i), reception.UnixMilli())))
				}
				ss, _, err := DecoderRemoteWrite(pbRequete(series...), LimitesDecodageDefaut())
				if err != nil {
					t.Error(err)
					return
				}
				ls, _, err := DecoderJsonline(strings.NewReader(strings.Repeat(`{"_msg":"`+qui+`","host":"`+qui+`"}`+"\n", 30)), false, LimitesLogsDefaut(), reception)
				if err != nil {
					t.Error(err)
					return
				}
				// D'autres requêtes passent, avec d'autres textes.
				_, _, _ = DecoderRemoteWrite(pbRequete(pbSerie([][2]string{{"__name__", "autre"}, {"instance", "xxxxxxxxxxxx"}}, pbPoint(1, 1))), LimitesDecodageDefaut())
				_, _, _ = DecoderJsonline(strings.NewReader(strings.Repeat(`{"_msg":"xxxxxxxxxxxxxxxx"}`+"\n", 30)), false, LimitesLogsDefaut(), reception)
				if len(ss) != 30 || len(ls) != 30 {
					t.Errorf("%d séries, %d lignes", len(ss), len(ls))
					return
				}
				for i := range ss {
					if ss[i].Valeur("instance") != qui || ss[i].Valeur("cpu") != fmt.Sprint(i) || ls[i].Msg != qui || ls[i].Champs["host"] != qui {
						t.Errorf("%s, rang %d : %+v %+v", qui, i, ss[i], ls[i])
						return
					}
				}
			}
		})
	}
	g.Wait()
}

// Un lecteur gardé d'une autre limite ne change pas la longueur maximale
// d'une ligne.
func TestLecteurReutiliseGardeLaLimite(t *testing.T) {
	grand, petit := LimitesLogsDefaut(), LimitesLogsDefaut()
	petit.MaxLigne = 1024
	longue := `{"_msg":"` + strings.Repeat("a", 4000) + `"}` + "\n"
	for range 20 {
		if ls, n, err := DecoderJsonline(strings.NewReader(longue), false, grand, reception); err != nil || len(ls) != 1 || n != 0 {
			t.Fatalf("grande limite : %d %d %v", len(ls), n, err)
		}
		if ls, n, err := DecoderJsonline(strings.NewReader(longue), false, petit, reception); err != nil || len(ls) != 0 || n != 1 {
			t.Fatalf("petite limite : %d %d %v", len(ls), n, err)
		}
	}
}

func BenchmarkPetitLotLogs(b *testing.B) {
	lot := strings.Repeat(`{"_msg":"connexion acceptée","host":"pc","job":"systemd-journal"}`+"\n", 10)
	b.ReportAllocs()
	for b.Loop() {
		if _, _, err := DecoderJsonline(strings.NewReader(lot), false, LimitesLogsDefaut(), reception); err != nil {
			b.Fatal(err)
		}
	}
}
