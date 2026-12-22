// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"os"
	"strings"
	"testing"
)

// Affichage sur téléphone (SPEC § 288) : la carte de chaleur reste un
// tableau (en cartes, ses cases vides disparaissent) et les grands chiffres
// de la fiche machine sont réservés à l'ordinateur.
func TestTelephone288(t *testing.T) {
	for fichier, voulu := range map[string]string{
		"statique/js/14-phone.js": `:not(.table-chaleur)`,
		"statique/mirador.css":    `@media (min-width: 641px) { .resume-vue .tuile b { font-size: 22px; } }`,
	} {
		b, err := os.ReadFile(fichier)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), voulu) {
			t.Errorf("%s : %q absent", fichier, voulu)
		}
	}
}

// Fabricant pas répété quand le modèle commence par lui.
func TestNomMateriel(t *testing.T) {
	for _, c := range [][3]string{
		{"HP", "HP EliteDesk 800 G3 DM 65W", "HP EliteDesk 800 G3 DM 65W"},
		{"LENOVO", "Lenovo ThinkStation", "Lenovo ThinkStation"},
		{"Dell Inc.", "PowerEdge R720", "Dell Inc. PowerEdge R720"},
		{"HP", "HPE ProLiant", "HP HPE ProLiant"}, // autre mot : gardé
		{"QEMU", "", "QEMU"}, {"", "X1", "X1"}, {"", "", ""},
	} {
		if v := nomMateriel(c[0], c[1]); v != c[2] {
			t.Errorf("%q + %q : %q, attendu %q", c[0], c[1], v, c[2])
		}
	}
}
