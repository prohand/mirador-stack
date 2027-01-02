// SPDX-License-Identifier: GPL-3.0-or-later

package installagent

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fausseCommande : programme d'essai, mis devant les vrais dans PATH.
func fausseCommande(t *testing.T, dossier, nom, code string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dossier, nom), []byte("#!/bin/bash\n"+code), 0o700); err != nil { // #nosec G306 -- programme d'essai
		t.Fatal(err)
	}
}

// Pare-feu nftables strict avec un gros jeu de règles (listes de blocage) :
// « grep -q » s'arrêtait à la première ligne, nft échouait (SIGPIPE), et le
// script croyait qu'il n'y avait pas de pare-feu.
func TestDetectionPareFeuGrosJeuDeRegles(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash absent")
	}
	s := string(Script)
	i := strings.Index(s, "\nINPUT_RESTRICTIF=non\n")
	j := strings.Index(s, "\nPHYSIQUE=non\n")
	if i < 0 || j < i {
		t.Fatal("détection du pare-feu introuvable dans le script")
	}
	for politique, voulu := range map[string]string{"drop": "oui", "accept": "non"} {
		d := t.TempDir()
		fausseCommande(t, d, "iptables", "exit 1\n")
		fausseCommande(t, d, "nft", `echo "  type filter hook input priority 0; policy `+politique+`;"
for ((k = 0; k < 20000; k++)); do echo "    198.51.100.1, 198.51.100.2, 198.51.100.3, 198.51.100.4,"; done || exit 1
`)
		cmd := exec.Command("bash", "-c", "set -euo pipefail\n"+s[i:j]+"\necho \"$INPUT_RESTRICTIF\"") // #nosec G204 -- code du dépôt
		cmd.Env = []string{"PATH=" + d + ":" + os.Getenv("PATH")}
		if g, err := cmd.Output(); err != nil || strings.TrimSpace(string(g)) != voulu {
			t.Errorf("policy %s : %q, voulu %s (%v)", politique, g, voulu, err)
		}
	}
}

// Script relancé sans --docker-reseau sur une machine où une autre plage avait
// été choisie : il s'arrêtait après avoir changé le programme et la
// configuration. La plage du réseau en place est reprise.
func TestPlageDockerReprise(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash absent")
	}
	if !strings.Contains(string(Script), "\n[ -n \"$PROXY_PLAGE\" ] || PROXY_PLAGE=$(plage_en_place)\nplage_relais \"$PROXY_PLAGE\"\n") {
		t.Error("plage_en_place pas appelée")
	}
	code := "set -euo pipefail\nPROXY_RESEAU=mirador-docker\ndie() { echo \"$1\" >&2; exit 1; }\n" +
		fonctionScript(t, "plage_relais") + "\n" + fonctionScript(t, "plage_en_place") + "\nplage_en_place"
	const defaut = "172.31.254.0/29"
	for docker, voulue := range map[string]string{
		"echo 10.99.0.8/29":               "10.99.0.8/29",
		"echo " + defaut:                  defaut,
		"exit 1":                          defaut, // pas encore de réseau, ou Docker arrêté
		"echo 10.99.0.0/16":               defaut, // pas faite par le script
		"echo 10.99.0.8/29fd00:1::/64":    defaut,
		"echo Cannot connect >&2; exit 1": defaut,
	} {
		d := t.TempDir()
		fausseCommande(t, d, "docker", docker+"\n")
		cmd := exec.Command("bash", "-c", code) // #nosec G204 -- code du dépôt
		cmd.Env = []string{"PATH=" + d + ":" + os.Getenv("PATH")}
		if g, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(g)) != voulue {
			t.Errorf("%s : %q, voulue %s (%v)", docker, g, voulue, err)
		}
	}
}

// PowerShell (le vrai essai est dans la CI Windows) : la configuration en place
// n'est remplacée qu'après la vérification de la nouvelle.
func TestScriptWindowsConfigurationVerifieeAvant(t *testing.T) {
	s := string(ScriptWindows)
	verif, ecrit := strings.Index(s, "-verifier -config $essai"), strings.Index(s, "Ecrire-SansBOM $Config ")
	if verif < 0 || ecrit < verif || strings.Count(s, "Ecrire-SansBOM $Config ") != 1 {
		t.Errorf("vérification à l'octet %d, écriture à l'octet %d", verif, ecrit)
	}
}
