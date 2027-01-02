// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"strings"
	"testing"
	"time"
)

// Intervalle choisi dans l'interface, plus long que le rythme lent écrit dans
// le fichier de la machine : toute la configuration distante était refusée.
func TestIntervalleDistantEtLentLocal(t *testing.T) {
	local := base()
	local.Intervalle, local.IntervalleLent = 15*time.Second, 30*time.Second
	for doc, attendu := range map[string][2]time.Duration{
		`{"intervalle":"45s","systemd":false}`: {45 * time.Second, 45 * time.Second},
		`{"intervalle":"20s"}`:                 {20 * time.Second, 30 * time.Second},
		`{"intervalle_lent":"10s"}`:            {15 * time.Second, 15 * time.Second},
		`{"intervalle_lent":"5m"}`:             {15 * time.Second, 5 * time.Minute},
	} {
		d, err := Decoder(strings.NewReader(doc))
		if err != nil {
			t.Fatal(err)
		}
		a, err := Appliquer(local, d)
		if err != nil {
			t.Errorf("%s refusé : %v", doc, err)
			continue
		}
		if a.Intervalle != attendu[0] || a.IntervalleLent != attendu[1] {
			t.Errorf("%s : %s et %s", doc, a.Intervalle, a.IntervalleLent)
		}
	}
	// Les deux valeurs envoyées ensemble : une incohérence reste refusée.
	d, err := Decoder(strings.NewReader(`{"intervalle":"45s","intervalle_lent":"20s"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Appliquer(local, d); err == nil {
		t.Error("rythmes incohérents acceptés")
	}
}
