// SPDX-License-Identifier: GPL-3.0-or-later

package modeles

import (
	"strings"
	"testing"
)

// « humanize }} jours » donnait « 333.3m jours » le dernier jour.
func TestModelesSansJoursMilli(t *testing.T) {
	for _, m := range Fournis() {
		for _, r := range m.Regles {
			if strings.Contains(r.Resume, "humanize }} jour") {
				t.Errorf("%s, %s : écrire « {{ $value | jours }} »", m.Nom, r.Nom)
			}
			g := m.RegleAlerte(r)
			if _, err := g.Valider(); err != nil {
				t.Error(err)
			}
		}
	}
}
