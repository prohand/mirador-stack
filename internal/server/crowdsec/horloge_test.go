// SPDX-License-Identifier: GPL-3.0-or-later

package crowdsec

import (
	"testing"
	"time"

	"mirador-stack/internal/server/crowdsec/fausselapi"
)

// Un CrowdSec dont l'horloge avance (SPEC § 625) : ses alertes sont annoncées une
// fois, gardent leur heure, et ne redeviennent pas neuves à chaque lecture.
func TestHorlogeEnAvance(t *testing.T) {
	s, faux := banc(t)
	t0 := time.Now()
	tour(t, s, t0)
	for i := range 3 {
		faux.Ajouter(fausselapi.Alerte{T: t0.Add(time.Duration(5+i) * time.Minute), Scenario: "crowdsecurity/ssh-bf", Machine: "vps1", Valeur: "192.0.2.1", N: 6,
			Decisions: []fausselapi.Decision{{Fin: t0.Add(4 * time.Hour)}}})
	}
	annonces := 0
	s.ApresAlertes = func(l []Alerte) { annonces += len(l) }
	heure := int64(0)
	for i := 1; i <= 9; i++ { // l'heure des alertes finit par être dépassée
		tour(t, s, t0.Add(time.Duration(i)*time.Minute))
		l, err := s.Alertes(t.Context(), Filtre{}, 0, 10)
		if err != nil || len(l) != 3 {
			t.Fatalf("%d alertes, %v", len(l), err)
		}
		if heure == 0 {
			heure = l[0].T
		}
		if annonces != 3 || l[0].T != heure {
			t.Fatalf("minute %d : %d annonces, heure montrée %d puis %d", i, annonces, heure, l[0].T)
		}
	}
	// Une alerte de plus reste vue.
	faux.Ajouter(fausselapi.Alerte{T: t0.Add(20 * time.Minute), Scenario: "crowdsecurity/ssh-bf", Machine: "vps1", Valeur: "192.0.2.2", N: 6})
	if tour(t, s, t0.Add(10*time.Minute)); annonces != 4 {
		t.Errorf("nouvelle alerte : %d annonces", annonces)
	}
}
