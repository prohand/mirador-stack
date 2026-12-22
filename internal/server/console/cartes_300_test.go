// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// Retour du 23/12 (SPEC § 300) : la classe « en-cartes » est posée à toutes
// les largeurs, les cartes n'existent que sur téléphone. Une règle qui la
// vise hors d'un @media décale donc aussi les tableaux sur ordinateur.
func TestCartesTelephoneSeulement(t *testing.T) {
	brut, err := fs.ReadFile(fichiers, "statique/mirador.css")
	if err != nil {
		t.Fatal(err)
	}
	css := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(string(brut), "")
	var blocs []string // sélecteurs et @media ouverts
	vues, debut := 0, 0
	for i, c := range css {
		switch c {
		case '{':
			sel := strings.TrimSpace(css[debut:i])
			if strings.Contains(sel, "en-cartes") {
				vues++
				if len(blocs) == 0 || !strings.HasPrefix(blocs[0], "@media") {
					t.Errorf("règle de téléphone appliquée à toutes les largeurs : %s", sel)
				}
			}
			blocs = append(blocs, sel)
			debut = i + 1
		case '}':
			if len(blocs) > 0 {
				blocs = blocs[:len(blocs)-1]
			}
			debut = i + 1
		case ';':
			debut = i + 1
		}
	}
	if vues < 50 {
		t.Errorf("%d règles « en-cartes » lues : feuille de style mal analysée", vues)
	}
}
