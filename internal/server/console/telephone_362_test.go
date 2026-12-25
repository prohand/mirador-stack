// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// Place gagnée en haut des pages sur téléphone (SPEC § 362) : chaque
// formulaire de filtres à replier est marqué, et les boutons posés par le
// script restent cachés au-dessus de 640 px.
func TestTelephone362(t *testing.T) {
	lire := func(f string) string {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, p := range []string{"evenements", "envois", "cyber", "audit", "tableau"} {
		if !strings.Contains(lire("gabarits/pages/"+p+".html"), "data-filtres-tel>") {
			t.Errorf("%s : filtres pas repliés sur téléphone", p)
		}
	}
	// Une liste sans choix vide doit dire sa valeur de départ : sinon elle
	// compterait toujours comme un filtre actif.
	for p, defaut := range map[string]string{"evenements": "7j", "cyber": "24h", "audit": "7j"} {
		if !regexp.MustCompile(`name="periode"[^>]* data-defaut="` + defaut + `"`).MatchString(lire("gabarits/pages/" + p + ".html")) {
			t.Errorf("%s : période de départ absente", p)
		}
	}
	if !strings.Contains(lire("statique/mirador.css"), ".bouton-aide-page, .bouton-filtres, .choix-filtres, .choix-groupe, .voir-dispo { display: none; }") {
		t.Error("boutons du téléphone visibles sur ordinateur")
	}
	// La phrase d'un incident est une donnée : jamais derrière « ? ».
	if !strings.Contains(lire("gabarits/pages/incident.html"), `<p class="sous" data-donnees>`) {
		t.Error("incident : dates et machines cachées avec l'aide")
	}
}
