// SPDX-License-Identifier: GPL-3.0-or-later

package cyber

import (
	"regexp"
	"strings"
	"testing"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Chaque règle « securite » a un type d'attaque, ou une raison de ne pas en
// avoir (SPEC § 514).
func TestTypesAttaque(t *testing.T) {
	connues := map[string]bool{}
	for _, r := range alertes.ReglesMirador() {
		connues[r.Nom] = true
		_, ok := TypeDeRegle(r.Nom, nil)
		if r.Groupe == "securite" && ok == (SansType[r.Nom] != "") {
			t.Errorf("%s : type %v, raison %q", r.Nom, ok, SansType[r.Nom])
		}
	}
	for r := range typesRegles {
		if !connues[r] {
			t.Errorf("%s : règle inconnue", r)
		}
	}
	for r := range SansType {
		if !connues[r] {
			t.Errorf("%s : règle inconnue", r)
		}
	}
	re := regexp.MustCompile(`^T\d{4}(\.\d{3})?$`)
	voir := func(x TypeAttaque) {
		if !re.MatchString(x.ID) || x.NomEtape() == "" || x.Nom == "" || !i18n.Connu(x.Nom) || !i18n.Connu(x.NomEtape()) {
			t.Errorf("%+v : numéro, étape ou traduction", x)
		}
	}
	for _, m := range []map[string]TypeAttaque{typesRegles, typesTraces, typesEvenements} {
		for _, x := range m {
			voir(x)
		}
	}
	for _, x := range []TypeAttaque{typeCleSSH, typeService, typeTerminal, typePareFeu, typePAM} {
		voir(x)
	}
	for _, x := range [][3]string{
		{"FichierSensibleModifie", "Fichier modifié : /root/.ssh/authorized_keys", "T1098.004"},
		{"FichierSensibleModifie", "Fichier modifié : /etc/pam.d/sshd", "T1556.003"},
		{"FichierSensibleModifie", "Fichier ajouté : /etc/nginx/a", "T1098"},
		{"TacheSystemeModifiee", "Tâche ou service ajouté : /etc/systemd/system/x.service", "T1543.002"},
		{"TacheSystemeModifiee", "Tâche ou service ajouté : /etc/cron.d/x", "T1053"},
		{"ParefeuInputOuvert", "", "T1686"},
		{"CompteModifie", "Mot de passe changé : bob", "T1098"},
	} {
		if y, _ := TypeDeRegle(x[0], func(string) string { return x[1] }); y.ID != x[2] {
			t.Errorf("%v : %s", x, y.ID)
		}
	}
	if l := typeCleSSH.Lien(); !strings.HasSuffix(l, "/T1098/004/") {
		t.Error(l)
	}
}

func TestTraces(t *testing.T) {
	a := Trace{Machine: "web1", Genre: TraceTmp, Objet: "/tmp/go-build12345/x"}
	b := a
	b.Objet = "/tmp/go-build98765/x"
	if a.Cle() != b.Cle() || a.Cle() != "trace|web1|tmp|/tmp/go-build#/x" {
		t.Errorf("%s, %s", a.Cle(), b.Cle())
	}
	b.Conteneur = "forge"
	if a.Cle() == b.Cle() || b.Detail() != "Programme lancé depuis un dossier temporaire : /tmp/go-build98765/x (forge)" {
		t.Errorf("%s, %s", b.Cle(), b.Detail())
	}
	for g, p := range PhrasesTrace {
		if typesTraces[g].ID == "" || !strings.HasSuffix(p, " : ") {
			t.Errorf("genre %s", g)
		}
	}
	if len(GenresTraces) != len(PhrasesTrace) {
		t.Error("genres")
	}
}
