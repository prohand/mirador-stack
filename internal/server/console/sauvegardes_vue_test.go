// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"testing"
	"time"

	"mirador-stack/internal/server/sauvegarde"
)

// Heure des sauvegardes (retour du 21/11) : saisie dans le fuseau de
// l'interface. Depuis le 19/12 (SPEC § 245), gardée dans ce fuseau : même
// heure locale l'hiver et l'été. Anciens réglages (sans fuseau) : UTC.
func TestHeureSauvegarde(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Skip("fuseaux absents")
	}
	hiver := time.Date(2026, 11, 21, 10, 0, 0, 0, time.UTC)
	if got := heureLocale("02:43", paris, hiver); got != "03:43" {
		t.Errorf("UTC → Paris : %s", got)
	}
	ancien := sauvegarde.Reglages{Heure: "02:43"}
	if p := ancien.Prochaine(hiver); !p.Equal(time.Date(2026, 11, 22, 2, 43, 0, 0, time.UTC)) {
		t.Errorf("prochaine : %v", p)
	}
	if p := (sauvegarde.Reglages{Heure: "11:00"}).Prochaine(hiver); !p.Equal(time.Date(2026, 11, 21, 11, 0, 0, 0, time.UTC)) {
		t.Errorf("prochaine le jour même : %v", p)
	}
	r := sauvegarde.Reglages{Heure: "03:45", Fuseau: "Europe/Paris"}
	ete := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		t    time.Time
		veut string
	}{{hiver, "03:45"}, {ete, "03:45"}} {
		if p := r.Prochaine(c.t); p.In(paris).Format("15:04") != c.veut || !p.After(c.t) {
			t.Errorf("%v : %v", c.t, p.In(paris))
		}
	}
	// UTC : 02:45 l'hiver, 01:45 l'été (avant : 02:45 toute l'année).
	if got := r.Prochaine(ete).UTC().Format("15:04"); got != "01:45" {
		t.Errorf("été en UTC : %s", got)
	}
}
