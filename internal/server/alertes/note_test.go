// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"strings"
	"testing"
)

// Les renvois internes ne sortent plus à l'écran (SPEC § 535).
func TestNoteLisible(t *testing.T) {
	for note, voulu := range map[string]string{
		"SPEC § 199":                          "",
		"SPEC § 410 et 426":                   "",
		"SPEC § 4.6 bis : activée par défaut": "activée par défaut",
		"SPEC § 479 ; reste affichée 24 h ; rien la première semaine": "reste affichée 24 h ; rien la première semaine",
		"Demande du 27/11": "",
		"Demande du 27/11 : adresses du LAN ignorées":                            "adresses du LAN ignorées",
		"expression corrigée par mirador (SPEC § 45, § 245) : seuil adapté":      "expression corrigée par mirador : seuil adapté",
		"expression corrigée par mirador (retour du 19/12, SPEC § 244) : sondes": "expression corrigée par mirador : sondes",
		"SPEC § 19 ; renommée par mirador (SPEC § 65) : ancien nom X":            "renommée par mirador : ancien nom X",
		"vu avec Paul du support (rappeler lundi) ; seuil monté":                 "vu avec Paul du support (rappeler lundi) ; seuil monté",
		"": "",
	} {
		if n := NoteLisible(note); n != voulu {
			t.Errorf("%q : %q, attendu %q", note, n, voulu)
		}
	}
	// Aucune règle fournie ne montre un renvoi.
	for _, r := range ReglesMirador() {
		if n := NoteLisible(r.Note); strings.Contains(n, "SPEC") || strings.Contains(n, "Demande du") {
			t.Errorf("%s : renvoi encore visible : %q", r.Nom, n)
		}
	}
}
