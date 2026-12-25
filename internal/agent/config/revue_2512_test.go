// SPDX-License-Identifier: GPL-3.0-or-later

package config

import "testing"

// Revue du 25/12, n° 27 : un chemin « / » est accepté quel que soit le
// système qui le vérifie. Sous Windows, filepath.Clean changeait les « / »
// et l'agent refusait toute sa configuration (le test ne peut échouer que
// là : la CI le lance sous Windows).
func TestCibleFichierWindows(t *testing.T) {
	for _, c := range []string{"/srv/sauvegardes/*.tar.gz", "/srv/etc.tar", "/a"} {
		if err := ValiderCible("fichier", c); err != nil {
			t.Errorf("%s : %v", c, err)
		}
	}
	if err := ValiderCible("dossier", "/srv/sauvegardes"); err != nil {
		t.Error(err)
	}
	for _, c := range []string{"/srv/../etc", "/srv//x", "srv/x", `/srv\x/*`, "/srv/", "/*/x"} {
		if ValiderCible("fichier", c) == nil {
			t.Errorf("accepté : %s", c)
		}
	}
}
