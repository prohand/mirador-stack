// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"os"
	"strings"
	"testing"
)

// Logs sur téléphone (SPEC § 337) : un nom de conteneur long passe à la ligne
// au lieu d'élargir la liste, et Safari n'agrandit plus certains textes seul.
func TestTelephone337(t *testing.T) {
	b, err := os.ReadFile("statique/mirador.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, voulu := range []string{
		`html { -webkit-text-size-adjust: 100%; text-size-adjust: 100%; }`,
		`.logs-table tr.logs-ligne-log { display: grid; grid-template-columns: auto minmax(0, 1fr) auto;`,
		`.logs-table tr.logs-ligne-log td.logs-qui { white-space: normal; overflow-wrap: anywhere; }`,
		`table.formulaire.reglages-service td:last-child { white-space: normal; }`,
	} {
		if !strings.Contains(string(b), voulu) {
			t.Errorf("%q absent", voulu)
		}
	}
}
