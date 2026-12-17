// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"

	"mirador-stack/internal/server/auth"
)

// TestMesureSauvegardes (MESURE_SAUVEGARDES=1) : page Sauvegardes et
// rapport de la semaine avec 1 000 VM sauvegardées dans 2 datastores PBS
// (SPEC § 236.10 : section « Dernière copie par VM ou machine »).
//
//	MESURE_SAUVEGARDES=1 go test ./internal/server/console -run TestMesureSauvegardes -v
func TestMesureSauvegardes(t *testing.T) {
	if os.Getenv("MESURE_SAUVEGARDES") == "" {
		t.Skip("MESURE_SAUVEGARDES non défini")
	}
	b := nouveauBanc(t)
	fin := float64(b.h.maintenant().Add(-3 * time.Hour).Unix())
	var series []serieTest
	for i := range 1000 {
		id := fmt.Sprint(100 + i)
		for _, ds := range []string{"principal", "s3-offsite"} {
			series = append(series, serieTest{[]string{"__name__", "mirador_pbs_groupe_derniere_timestamp_seconds", "job", "node", "instance", "pbs1", "datastore", ds, "groupe", "vm/" + id}, constante(fin)})
		}
		series = append(series, serieTest{[]string{"__name__", "mirador_pve_invite_info", "job", "node", "instance", "pve1", "id", id, "type", "qemu", "nom", "vm-" + id, "noeud", "pve1"}, constante(1)})
	}
	b.metriquesSimulees(t, series)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	vider := func() {
		b.c.cache.mu.Lock()
		clear(b.c.cache.tout)
		b.c.cache.mu.Unlock()
	}
	for _, u := range []string{"/backups", "/backups?q=vm-512"} {
		var total time.Duration
		var taille int
		for range 10 {
			vider()
			debut := time.Now()
			code, corps, _ := b.get(cl, u)
			total += time.Since(debut)
			if code != 200 {
				t.Fatalf("%s : code %d", u, code)
			}
			taille = len(corps)
		}
		t.Logf("%-22s %6.1f ms  %4d Kio", u, float64(total.Microseconds())/10000, taille/1024)
	}
	var total time.Duration
	for range 10 {
		vider()
		debut := time.Now()
		_ = b.c.texteRapportSauv(context.Background(), b.h.maintenant())
		total += time.Since(debut)
	}
	t.Logf("rapport de la semaine  %6.1f ms", float64(total.Microseconds())/10000)
	// Part de la section « Dernière copie » seule.
	hr, _ := http.NewRequest(http.MethodGet, "/backups", nil)
	q := &req{r: hr, s: &auth.Session{}, t: b.h.maintenant()}
	total = 0
	for range 10 {
		vider()
		debut := time.Now()
		_ = b.c.copiesSauv(context.Background(), q, nil)
		total += time.Since(debut)
	}
	t.Logf("dont dernière copie    %6.1f ms", float64(total.Microseconds())/10000)
}
