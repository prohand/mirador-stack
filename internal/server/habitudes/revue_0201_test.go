// SPDX-License-Identifier: GPL-3.0-or-later

package habitudes

import (
	"context"
	"errors"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
)

type lecteurCasse struct {
	*alertes.Lecteur
	casse bool
}

func (l *lecteurCasse) Instant(ctx context.Context, e string, t time.Time) ([]alertes.Echantillon, error) {
	if l.casse {
		return nil, errors.New("base illisible")
	}
	return l.Lecteur.Instant(ctx, e, t)
}

func (l *lecteurCasse) Plage(ctx context.Context, e string, a, b time.Time, p time.Duration) ([]alertes.Courbe, time.Duration, error) {
	if l.casse {
		return nil, 0, errors.New("base illisible")
	}
	return l.Lecteur.Plage(ctx, e, a, b, p)
}

// Lecture des mesures en échec : « inhabituel » restait affiché pour toujours.
func TestHabitudesLectureEnEchec(t *testing.T) {
	now := time.Date(2026, 12, 20, 15, 30, 0, 0, time.UTC)
	l := &lecteurCasse{Lecteur: parc(t, now, now.Add(-90*time.Minute), 2)}
	s := suivi(l, "web1", "web2")
	s.Tour(t.Context(), now)
	if len(s.Etats(now)) == 0 {
		t.Fatal("aucun état au départ")
	}
	l.casse = true
	passer := func(jusqua time.Duration) {
		for d := time.Minute; d <= jusqua; d += time.Minute {
			s.Tour(t.Context(), now.Add(d))
		}
	}
	passer(10 * time.Minute)
	if len(s.Etats(now.Add(10*time.Minute))) == 0 {
		t.Error("états effacés pour une panne de 10 min")
	}
	passer(time.Hour)
	if r := s.Etats(now.Add(time.Hour)); len(r) != 0 {
		t.Errorf("après une heure d'échec, encore %d états", len(r))
	}
}
