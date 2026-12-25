// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"os"
	"strings"
	"testing"
)

// Fiche d'une sonde sur téléphone (SPEC § 338) : liens sur une ligne qui
// défile, état en premier avec sa couleur, légende sans cadre de tableau.
func TestTelephone338(t *testing.T) {
	for fichier, voulus := range map[string][]string{
		"statique/mirador.css": {
			`.liens-fiche { flex-wrap: nowrap; overflow-x: auto;`,
			`.uplot .u-legend tr.u-series > th, .uplot .u-legend tr.u-series > td { padding: 0; border: 0; }`,
		},
		"statique/js/17-small-tools.js": {`".onglets, .segment, .liens-fiche, .rangee-defile"`},
		"gabarits/pages/fiche.html":     {`{{else if eq .Classe "ok"}} bon{{end}}`, `entete-carte tete-courbe`},
		"fiches.go":                     {`d.Tuiles = []tuileFiche{{q.T("État"), q.T(e.Etat), e.Pastille()}, {q.T("Disponibilité 30 j"), dispo(pannes[cle]), ""}`},
	} {
		b, err := os.ReadFile(fichier)
		if err != nil {
			t.Fatal(err)
		}
		for _, voulu := range voulus {
			if !strings.Contains(string(b), voulu) {
				t.Errorf("%s : %q absent", fichier, voulu)
			}
		}
	}
}
