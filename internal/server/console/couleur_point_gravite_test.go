// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"os"
	"regexp"
	"testing"
)

// Retour du 12/12 (SPEC § 207) : le point de couleur d'un groupe d'alertes
// avait des couleurs fixes (bleu foncé) ; en mode sombre il ne ressemblait
// ni à la pastille « Info » ni à la tuile « Infos ». Il suit le thème.
func TestPointGraviteCouleursDuTheme(t *testing.T) {
	b, err := os.ReadFile("statique/mirador.css")
	if err != nil {
		t.Fatal(err)
	}
	regles := regexp.MustCompile(`(?m)^\.point-gravite[^{]*\{[^}]*\}`).FindAllString(string(b), -1)
	if len(regles) != 3 {
		t.Fatalf("3 règles .point-gravite attendues, %d trouvées", len(regles))
	}
	for _, r := range regles {
		if regexp.MustCompile(`#[0-9A-Fa-f]{3,6}\b`).MatchString(r) {
			t.Errorf("couleur fixe dans %q : utiliser les variables du thème", r)
		}
	}
	for _, v := range []string{"var(--info)", "var(--erreur)", "var(--attention-trait)"} {
		if !regexp.MustCompile(regexp.QuoteMeta(v)).MatchString(string(b)) {
			t.Errorf("%s attendu", v)
		}
	}
}
