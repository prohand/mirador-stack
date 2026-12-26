// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"os"
	"regexp"
	"testing"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Une carte « couverte » a une règle fournie qui prévient si elle tombe : la
// carte ne doit pas dire le contraire (SPEC § 416 : vu sur mailcow). Les
// cartes sont lues dans le code : une nouvelle est vérifiée d'office.
func TestCartesCouvertesPrevenues(t *testing.T) {
	re := regexp.MustCompile(`carteIntegration\{+Cle: "([^"]+)".*Couverte: true`)
	vues := map[string]bool{}
	for _, f := range []string{"integrations.go", "tunnels.go"} {
		code, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(code), -1) {
			vues[m[1]] = true
		}
	}
	if !vues["mail"] || !vues["bases"] || !vues["pangolin"] || len(vues) < 9 {
		t.Fatalf("cartes trouvées : %v", vues)
	}
	regles := alertes.ReglesMirador()
	for i := range regles {
		regles[i].Active = true
	}
	for cle := range vues {
		if a := resumerAlertes(&req{l: i18n.FR}, carteIntegration{Cle: cle, Couverte: true}, regles); a.Personne {
			t.Errorf("carte « %s » : dit que rien ne prévient", cle)
		}
	}
	// Deuxième serveur de messagerie ; règle coupée : l'avertissement est alors vrai.
	for i := range regles {
		if regles[i].Nom == "MailIllisible" {
			regles[i].Active = false
		}
	}
	a := resumerAlertes(&req{l: i18n.FR}, carteIntegration{Cle: "mail-2", Couverte: true}, regles)
	if !a.Personne || len(a.Coupees) != 1 {
		t.Errorf("règle coupée : %+v", a)
	}
}
