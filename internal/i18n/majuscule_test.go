// SPDX-License-Identifier: GPL-3.0-or-later

package i18n

import "testing"

// SPEC § 551 : un texte enregistré avant la majuscule garde sa traduction.
func TestAncienTexteEnMinuscules(t *testing.T) {
	const avant, apres = "Sauvegarde de mirador illisible", "Sauvegarde de Mirador illisible"
	if v := Message(EN, apres); v == apres {
		t.Fatal("texte sans traduction :", apres)
	}
	if v := Message(EN, avant); v != Message(EN, apres) {
		t.Errorf("ancien texte : %q", v)
	}
	if v := Message(FR, avant); v != avant {
		t.Errorf("français changé : %q", v)
	}
	for _, x := range [][2]string{
		{"service mirador-blocage arrêté", "service mirador-blocage arrêté"},
		{"mirador_up et /var/lib/mirador/x", "mirador_up et /var/lib/mirador/x"},
		{"dans mirador.", "dans Mirador."}, {"mirador.exemple.fr", "mirador.exemple.fr"},
		{"mirador : essai (mirador)", "Mirador : essai (Mirador)"},
	} {
		if v := nomAvecMajuscule(x[0]); v != x[1] {
			t.Errorf("%q → %q, attendu %q", x[0], v, x[1])
		}
	}
}
