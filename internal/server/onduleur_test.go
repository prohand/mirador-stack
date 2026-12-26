// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/notif"
)

// fauxOnduleur : nombre de séries présentes maintenant, avant, et sur batterie.
type fauxOnduleur struct {
	present, avant, batterie int
	err                      error
	t                        time.Time
}

func (f fauxOnduleur) Instant(_ context.Context, expr string, t time.Time) ([]alertes.Echantillon, error) {
	if _, err := alertes.AnalyserExpr(expr); err != nil {
		return nil, err
	}
	if !strings.Contains(expr, `instance="n\"as"`) {
		return nil, errors.New("machine mal citée : " + expr)
	}
	n := f.present
	if strings.Contains(expr, "OB") {
		n = f.batterie
	} else if t.Before(f.t) {
		n = f.avant
	}
	return make([]alertes.Echantillon, n), f.err
}

func TestEtatOnduleur(t *testing.T) {
	t0 := time.Now()
	for nom, c := range map[string]struct {
		f    fauxOnduleur
		veut notif.EtatOnduleur
	}{
		"courant revenu": {fauxOnduleur{present: 1, avant: 1}, notif.OnduleurSecteur},
		"sur batterie":   {fauxOnduleur{present: 1, avant: 1, batterie: 1}, notif.OnduleurBatterie},
		"NAS éteint":     {fauxOnduleur{avant: 1}, notif.OnduleurAbsent},
		"autre mesure":   {fauxOnduleur{}, notif.OnduleurInconnu},
		"base illisible": {fauxOnduleur{present: 1, err: errors.New("x")}, notif.OnduleurAbsent},
	} {
		c.f.t = t0
		if g := etatOnduleur(t.Context(), c.f, `n"as`, t0.Add(-time.Hour), t0); g != c.veut {
			t.Errorf("%s : %d, %d attendu", nom, g, c.veut)
		}
	}
}
