// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"os"
	"regexp"
	"testing"
)

// Retour du 12/12 (SPEC § 206) : « Vérifier » sur la page Alertes répondait
// « HTTP 404 : Page introuvable ». Le formulaire a un champ caché nommé
// « action » : dans un navigateur, form.action renvoie alors ce champ, pas
// l'adresse du formulaire, et la demande partait vers une fausse adresse.
// Le script doit lire l'adresse avec getAttribute("action").
func TestScriptSansFormAction(t *testing.T) {
	b, err := os.ReadFile("statique/mirador.js")
	if err != nil {
		t.Fatal(err)
	}
	if x := regexp.MustCompile(`\b(f|form|formulaire)\.action\b`).FindAll(b, -1); len(x) > 0 {
		t.Errorf("mirador.js : %d usage(s) de form.action (piège du champ « action ») : utiliser getAttribute(\"action\")", len(x))
	}
	if !regexp.MustCompile(`fetch\(f\.getAttribute\("action"\)`).Match(b) {
		t.Error("« Vérifier » de la page Alertes : adresse lue avec getAttribute attendue")
	}
}
