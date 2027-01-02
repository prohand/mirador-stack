// SPDX-License-Identifier: GPL-3.0-or-later

package majserveur

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fonctionsReglages : bloc « reglages » d'installer-maj-serveur.sh.
func fonctionsReglages(t *testing.T) (script, bloc string) {
	t.Helper()
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("pas de sh")
	}
	brut, err := os.ReadFile("../../deploy/serveur/installer-maj-serveur.sh")
	if err != nil {
		t.Fatal(err)
	}
	s := string(brut)
	i, j := strings.Index(s, "# --- début reglages"), strings.Index(s, "# --- fin reglages")
	if i < 0 || j < i {
		t.Fatal("bloc reglages introuvable dans le script")
	}
	return s, s[i:j]
}

func lancerSh(t *testing.T, code string, args ...string) string {
	t.Helper()
	sortie, err := exec.Command("sh", append([]string{"-c", "set -eu\n" + code, "test"}, args...)...).CombinedOutput() // #nosec G204 -- code du dépôt
	if err != nil {
		t.Fatalf("%v\n%s", err, sortie)
	}
	return strings.TrimSuffix(string(sortie), "\n")
}

// Dossier du compose donné avec un « / » à la fin (complétion du shell) :
// écrit tel quel, puis refusé par le service. Toujours la forme attendue.
func TestInstallerMajDossierAvecBarre(t *testing.T) {
	s, bloc := fonctionsReglages(t)
	if i := strings.Index(s, "\nDOSSIER=$(dossier_simple \"$DOSSIER\")\n"); i < 0 || i > strings.Index(s, "Téléchargement de") {
		t.Error("dossier_simple pas appelée avant le téléchargement")
	}
	d := filepath.Join(t.TempDir(), "mirador")
	if err := os.Mkdir(d, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, x := range []string{d, d + "/", d + "//", "/" + d, d + "/.", d + "/../mirador/"} {
		g := lancerSh(t, bloc+"dossier_simple \"$1\"", x)
		if g != d {
			t.Errorf("%s : %q", x, g)
		}
		if _, err := LireReglages(strings.NewReader("DOSSIER_COMPOSE=" + g + "\nCLES_PUBLIQUES=A\n")); err != nil {
			t.Errorf("%s refusé par le service : %v", g, err)
		}
	}
}

// Script relancé avec un autre dossier (ou pour corriger le premier) : les
// unités le suivaient, les réglages gardaient l'ancien. Le reste ne change pas.
func TestInstallerMajDossierChange(t *testing.T) {
	s, bloc := fonctionsReglages(t)
	if !strings.Contains(s, "\n  garder_dossier \"$CONF\" \"$DOSSIER\"\n") {
		t.Error("garder_dossier pas appelée")
	}
	for _, avant := range []string{"DOSSIER_COMPOSE=/opt/mirador/\n", "DOSSIER_COMPOSE = \"/opt/autre\"\n", ""} {
		conf := filepath.Join(t.TempDir(), "conf")
		if err := os.WriteFile(conf, []byte("# mes notes\n"+avant+"CLES_PUBLIQUES=A, B\nDELAI=2m"), 0o600); err != nil {
			t.Fatal(err)
		}
		if g := lancerSh(t, bloc+"garder_dossier \"$1\" \"$2\"", conf, "/srv/mirador"); !strings.Contains(g, "/srv/mirador") {
			t.Errorf("changement pas dit : %q", g)
		}
		brut, _ := os.ReadFile(conf) // #nosec G304 -- dossier du test
		r, err := LireReglages(strings.NewReader(string(brut)))
		if err != nil || r.DossierCompose != "/srv/mirador" || r.DossierDemande != "/srv/mirador/maj" || len(r.ClesPubliques) != 2 ||
			r.Delai.String() != "2m0s" || !strings.HasPrefix(string(brut), "# mes notes\n") || strings.Count(string(brut), "DOSSIER_COMPOSE") != 1 {
			t.Errorf("%q : %v\n%s", avant, err, brut)
		}
	}
	// Même dossier, même entre guillemets : rien n'est réécrit.
	conf := filepath.Join(t.TempDir(), "conf")
	const texte = "DOSSIER_COMPOSE=\"/srv/mirador\" \nCLES_PUBLIQUES=A"
	if err := os.WriteFile(conf, []byte(texte), 0o600); err != nil {
		t.Fatal(err)
	}
	g := lancerSh(t, bloc+"garder_dossier \"$1\" \"$2\"", conf, "/srv/mirador")
	if brut, _ := os.ReadFile(conf); g != "" || string(brut) != texte { // #nosec G304 -- dossier du test
		t.Errorf("réécrit sans raison : %q %q", g, brut)
	}
}

// .env sans retour à la ligne final : la ligne ajoutée se collait à la
// dernière (« TZ=Europe/ParisMIRADOR_VERSION=… »).
func TestInstallerMajEnvSansFinDeLigne(t *testing.T) {
	s, bloc := fonctionsReglages(t)
	for _, x := range []string{"\najouter_env \"$ENV\" MIRADOR_VERSION \"$VERSION\"\n", "\najouter_env \"$ENV\" MIRADOR_IMAGE \""} {
		if !strings.Contains(s, x) {
			t.Errorf("%q absent du script", x)
		}
	}
	for avant, voulu := range map[string]string{
		"":                                  "MIRADOR_VERSION=0.6.0\nMIRADOR_IMAGE=i:0.6.0\n",
		"TZ=Europe/Paris":                   "TZ=Europe/Paris\nMIRADOR_VERSION=0.6.0\nMIRADOR_IMAGE=i:0.6.0\n",
		"TZ=Europe/Paris\n":                 "TZ=Europe/Paris\nMIRADOR_VERSION=0.6.0\nMIRADOR_IMAGE=i:0.6.0\n",
		"MIRADOR_VERSION=0.5.0":             "MIRADOR_VERSION=0.5.0\nMIRADOR_IMAGE=i:0.6.0\n",
		"MIRADOR_IMAGE=x\nMIRADOR_VERSION=": "MIRADOR_IMAGE=x\nMIRADOR_VERSION=",
	} {
		env := filepath.Join(t.TempDir(), ".env")
		if err := os.WriteFile(env, []byte(avant), 0o600); err != nil {
			t.Fatal(err)
		}
		lancerSh(t, bloc+"ajouter_env \"$1\" MIRADOR_VERSION 0.6.0; ajouter_env \"$1\" MIRADOR_IMAGE i:0.6.0", env)
		if brut, _ := os.ReadFile(env); string(brut) != voulu { // #nosec G304 -- dossier du test
			t.Errorf("%q : %q, voulu %q", avant, brut, voulu)
		}
	}
}
