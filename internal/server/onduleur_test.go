// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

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

// Onduleur lu par sa carte réseau : l'état est la valeur de la série.
type onduleurReseau float64

func (o onduleurReseau) Instant(_ context.Context, expr string, _ time.Time) ([]alertes.Echantillon, error) {
	if !strings.Contains(expr, "mirador_onduleur_source") {
		return nil, errors.New("lecture inattendue : " + expr)
	}
	return []alertes.Echantillon{{Etiquettes: labels.FromStrings("__name__", "mirador_onduleur_source"), Valeur: float64(o)}}, nil
}

func TestEtatOnduleurReseau(t *testing.T) {
	for v, veut := range map[onduleurReseau]notif.EtatOnduleur{3: notif.OnduleurSecteur, 5: notif.OnduleurBatterie, 6: notif.OnduleurSecteur,
		2: notif.OnduleurAbsent} { // batterie vide, sortie coupée : le courant n'est pas revenu
		if g := etatOnduleur(t.Context(), v, "ups", time.Now().Add(-time.Hour), time.Now()); g != veut {
			t.Errorf("source %v : %d, %d attendu", v, g, veut)
		}
	}
}
