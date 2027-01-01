// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"os"
	"strings"
	"testing"

	"mirador-stack/internal/i18n"
)

// « Régler » sur la page d'une alerte : le bouton anglais porte le nom que
// donne l'aide (SPEC § 598). Il s'appelait « Settings », l'aide disait « Set up ».
func TestReglerMemeNomQueLAide(t *testing.T) {
	bouton := i18n.T(i18n.EN, "Régler ▾")
	nom := i18n.T(i18n.EN, "Régler")
	if bouton != nom+" ▾" {
		t.Errorf("bouton « %s », ailleurs « %s »", bouton, nom)
	}
	aide, err := os.ReadFile("../../../docs/en/help.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(aide), "click “"+nom+"”. Enter the new threshold") {
		t.Errorf("l'aide anglaise ne parle pas du bouton « %s »", nom)
	}
}

// Sondes : une sixième case (« En problème ») ne passe pas seule à la ligne.
func TestSixiemeCaseSurLaLigne(t *testing.T) {
	css, err := fichiers.ReadFile("statique/mirador.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, regle := range []string{
		"main :is(.resume-alertes, .kpis):has(> :nth-child(6)) { --case: 120px; }",
		"@media (max-width: 1199px) { main :is(.resume-alertes, .kpis):has(> :nth-child(6)) { --case: 30%; } }",
	} {
		if !strings.Contains(string(css), regle) {
			t.Errorf("règle absente : %s", regle)
		}
	}
}
