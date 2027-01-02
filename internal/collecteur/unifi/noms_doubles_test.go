// SPDX-License-Identifier: GPL-3.0-or-later

package unifi

import (
	"slices"
	"strings"
	"testing"

	"mirador-stack/internal/agent/metrics"
)

// Deux bornes du même nom sur un site : deux suites de mesures différentes.
// Une borne au nom unique garde son nom.
func TestNomsEnDouble(t *testing.T) {
	var b metrics.Batch
	Ajouter(&b, "site", Donnees{Appareils: []Appareil{
		{Nom: "Borne", Mac: "00:16:3e:00:00:0a", Etat: 1},
		{Nom: "Borne", Mac: "00:16:3e:00:00:0b", Etat: 1},
		{Nom: "Switch", Mac: "00:16:3e:00:00:0c", Etat: 1},
		{Nom: strings.Repeat("n", 64), Mac: "00:16:3e:00:00:0d", Etat: 1},
		{Nom: strings.Repeat("n", 64), Mac: "00:16:3e:00:00:0e", Etat: 1},
	}})
	var noms []string
	for _, s := range b.Samples {
		if s.Name != "unpoller_device_uptime_seconds" {
			continue
		}
		for _, l := range s.Labels {
			if l.Name == "name" {
				noms = append(noms, l.Value)
			}
		}
	}
	long := strings.Repeat("n", 54)
	if voulus := []string{"Borne (00:0a)", "Borne (00:0b)", "Switch", long + " (00:0d)", long + " (00:0e)"}; !slices.Equal(noms, voulus) {
		t.Errorf("noms : %q, voulus %q", noms, voulus)
	}
}
