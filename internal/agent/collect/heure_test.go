// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package collect

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestHeure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const periodeHeure = 15 * time.Minute
		appels, ok, panne := 0, true, error(nil)
		h := &Heure{maintenant: time.Now, periode: periodeHeure, lire: func() (releveHeure, error) {
			appels++
			return releveHeure{EtatConnu: true, OK: ok}, panne
		}}
		passage := func(attendu float64, present bool) {
			t.Helper()
			p := collecter(t, h)
			if v, la := p["mirador_heure_synchronisee"]; la != present || v != attendu {
				t.Fatalf("%v (présent %v), attendu %v (%v)", v, la, attendu, present)
			}
			synctest.Wait()
		}
		passage(0, false) // réponse pas encore là
		passage(1, true)
		if appels != 1 {
			t.Fatalf("%d demandes en une minute", appels)
		}
		ok = false
		time.Sleep(periodeHeure)
		passage(1, true) // nouvelle demande lancée
		passage(0, true)
		// timedated en panne : dernière réponse gardée une heure, puis plus rien.
		panne = errors.New("panne")
		time.Sleep(periodeHeure)
		passage(0, true)
		time.Sleep(4 * periodeHeure)
		passage(0, false)
	})
}
