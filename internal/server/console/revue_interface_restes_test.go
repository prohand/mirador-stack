// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"mirador-stack/internal/i18n"
)

// A12 (SPEC § 182) : manifeste de l'application installée en anglais,
// tiré du français ; chaque langue a son adresse.
func TestManifesteAnglais(t *testing.T) {
	s := statiques["/static/mirador.en.webmanifest"]
	if s == nil {
		t.Fatal("manifeste anglais absent")
	}
	var m struct {
		Lang, Description string
		Shortcuts         []struct{ Name, URL string }
	}
	if err := json.Unmarshal(s.brut, &m); err != nil {
		t.Fatal(err)
	}
	if m.Lang != "en" || strings.Contains(m.Description, "métriques") {
		t.Errorf("langue ou description : %q %q", m.Lang, m.Description)
	}
	noms := map[string]string{}
	for _, r := range m.Shortcuts {
		noms[r.URL] = r.Name
	}
	if noms["/alerts"] != "Alerts" || noms["/mirador-health"] != "mirador health" {
		t.Errorf("raccourcis : %v", noms)
	}
	if adresseManifeste(i18n.EN) == adresseManifeste(i18n.FR) {
		t.Error("même manifeste pour les deux langues")
	}
}

// A6 et A9 (SPEC § 182) : menu « Trier » des alertes et du parc sur
// téléphone, raccourcis « / » et « ? », « ⌘ K » sur Mac.
func TestRaccourcisEtTriTelephone(t *testing.T) {
	b, err := os.ReadFile("statique/mirador.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(b)
	for _, x := range []string{"function miradorMenuTri(", `miradorMenuTri(table, col ? col + ":"`, `e.key === "/"`, `e.key === "?"`, `"⌘ K"`} {
		if !strings.Contains(js, x) {
			t.Errorf("mirador.js : %q absent", x)
		}
	}
	if strings.Count(js, "miradorMenuTri(table, col") != 2 {
		t.Error("menu Trier attendu pour le parc et les alertes")
	}
}
