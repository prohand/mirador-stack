// SPDX-License-Identifier: GPL-3.0-or-later

package collecteur

import (
	"context"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"mirador-stack/internal/agent/metrics"
)

// Revue du 21/12 (SPEC § 274) : un relevé toutes les 15 min est renvoyé
// toutes les 2 min, sans trou de 5 min, avec des heures toujours croissantes.
func TestRepeterEntreDeuxReleves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, arret := context.WithCancel(context.Background())
		var mu sync.Mutex // les répétitions partent d'une autre tâche
		var recues []int64
		var lues []float64
		copie := func() ([]int64, []float64) {
			synctest.Wait()
			mu.Lock()
			defer mu.Unlock()
			return slices.Clone(recues), slices.Clone(lues)
		}
		envoyer := repeter(ctx, 15*time.Minute, repetitionTous, func(b *metrics.Batch) {
			mu.Lock()
			defer mu.Unlock()
			recues = append(recues, b.TimestampMs)
			lues = append(lues, b.Samples[0].Value)
		})
		lot := func(debut time.Time, v float64) {
			b := metrics.NewBatch(1, nil)
			b.Reset(debut.UnixMilli())
			b.Add("mirador_bmc_sante", v)
			envoyer(b)
		}
		lot(time.Now(), 1)
		time.Sleep(15 * time.Minute)
		debut := time.Now()
		time.Sleep(90 * time.Second) // lecture lente : une répétition part pendant ce temps
		lot(debut, 2)
		time.Sleep(time.Second)
		heures, valeurs := copie()
		if len(heures) < 8 {
			t.Fatalf("%d envois en 16 min, 8 au moins attendus", len(heures))
		}
		for i := 1; i < len(heures); i++ {
			if d := heures[i] - heures[i-1]; d <= 0 || d > (4*time.Minute).Milliseconds() {
				t.Errorf("écart %d ms entre les envois %d et %d", d, i-1, i)
			}
		}
		if valeurs[len(valeurs)-1] != 2 || valeurs[len(valeurs)-2] != 1 {
			t.Errorf("valeurs : %v", valeurs)
		}
		// Plus de lecture (bloquée) : la répétition s'arrête.
		time.Sleep(25 * time.Minute)
		heures, _ = copie()
		n := len(heures)
		time.Sleep(30 * time.Minute)
		if heures, _ = copie(); len(heures) != n {
			t.Error("un relevé trop vieux est encore répété")
		}
		arret()
		synctest.Wait()
	})
}

// Rythme rapide : rien n'est changé.
func TestRepeterRythmeRapide(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := 0
		envoyer := repeter(context.Background(), 2*time.Minute, repetitionTous, func(*metrics.Batch) { n++ })
		envoyer(metrics.NewBatch(1, nil))
		time.Sleep(20 * time.Minute)
		if n != 1 {
			t.Errorf("%d envois, 1 attendu", n)
		}
	})
}
