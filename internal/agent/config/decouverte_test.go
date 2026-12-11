// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"encoding/json"
	"testing"
)

// Découverte (SPEC § 197) : seul le rythme est lu, dans ses bornes (un
// champ de plus, ports ou adresses, est refusé à la lecture de la
// configuration distante : DisallowUnknownFields).
func TestDecouverteConfig(t *testing.T) {
	for brut, ok := range map[string]bool{
		`{"decouverte":{}}`:                    true,
		`{"decouverte":{"intervalle":"24h"}}`:  true,
		`{"decouverte":{"intervalle":"168h"}}`: true,
		`{"decouverte":{"intervalle":"1h"}}`:   false,
		`{"decouverte":{"intervalle":"200h"}}`: false,
	} {
		var c Collecteur
		if err := json.Unmarshal([]byte(brut), &c); err != nil {
			t.Fatal(err)
		}
		if err := c.Valider(); (err == nil) != ok || c.Decouverte == nil {
			t.Errorf("%s : %v", brut, err)
		}
	}
}
