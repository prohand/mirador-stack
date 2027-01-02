// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	scriptblocage "mirador-stack/deploy/blocage"
)

// TestScriptBlocageEssais (SPEC § 538) : le vrai script, avec de faux curl,
// nft et sleep. Une petite coupure n'est plus un échec.
func TestScriptBlocageEssais(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("pas de sh")
	}
	const jeton = "https://mirador.example/blocklist/JETONSECRET.txt"
	for _, x := range []struct {
		nom    string
		rates  string // essais ratés avant une bonne réponse
		liste  string
		reussi bool
		essais int
		dormi  string
	}{
		{"du premier coup", "0", "198.51.100.7\n", true, 1, ""},
		{"coupure courte", "3", "198.51.100.7\n2001:db8::1\n", true, 4, "10 20 40"},
		{"vraie panne", "99", "", false, 5, "10 20 40 60"},
		{"toujours une page web", "0", "<!DOCTYPE html>\n", false, 5, "10 20 40 60"},
		// Pendant un redémarrage, le proxy peut rendre sa page sans erreur (29/12).
		{"page web puis la liste", "page 2", "198.51.100.7\n", true, 3, "10 20"},
	} {
		t.Run(x.nom, func(t *testing.T) {
			d := t.TempDir()
			ecrire := func(nom, texte string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(d, nom), []byte(texte), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			lire := func(nom string) string {
				b, _ := os.ReadFile(filepath.Join(d, nom))
				return string(b)
			}
			s := string(scriptblocage.Script)
			s = strings.Replace(s, "FICHIER_URL=/etc/mirador-blocage.url", "FICHIER_URL="+d+"/url", 1)
			ecrire("script.sh", s)
			ecrire("url", jeton+"\n")
			ecrire("liste", x.liste)
			ecrire("id", "#!/bin/sh\necho 0\n")
			ecrire("sleep", "#!/bin/sh\necho $1 >>"+d+"/dormi\n")
			ecrire("nft", "#!/bin/sh\n[ \"$1\" = -f ] && cp \"$2\" "+d+"/regles\nexit 0\n")
			rates, page := x.rates, "0"
			if p, ok := strings.CutPrefix(x.rates, "page "); ok {
				rates, page = "0", p
			}
			ecrire("page", "<!DOCTYPE html>\n<title>502: Bad Gateway</title>\n")
			ecrire("curl", `#!/bin/sh
cat >>`+d+`/recu
echo "$*" >>`+d+`/options
n=$(wc -l <`+d+`/options)
[ "$n" -gt `+rates+` ] || { echo "curl: (22) 502" >&2; exit 22; }
printf 200
while [ "$1" != -o ]; do shift; done
[ "$n" -gt `+page+` ] || { cp `+d+`/page "$2"; exit 0; }
cp `+d+`/liste "$2"
`)
			cmd := exec.Command(sh, filepath.Join(d, "script.sh"), "--appliquer") // #nosec G204 -- script du projet
			cmd.Env = []string{"PATH=" + d + ":" + os.Getenv("PATH")}
			sortie, err := cmd.CombinedOutput()
			if (err == nil) != x.reussi {
				t.Fatalf("réussi : %v\n%s", err == nil, sortie)
			}
			if n := strings.Count(lire("options"), "\n"); n != x.essais {
				t.Errorf("%d essais, %d attendus\n%s", n, x.essais, sortie)
			}
			if a := strings.Join(strings.Fields(lire("dormi")), " "); a != x.dormi {
				t.Errorf("attentes %q, %q attendues", a, x.dormi)
			}
			if (lire("regles") != "") != x.reussi {
				t.Error("règles nft : appliquées seulement si la liste est bonne")
			}
			if x.reussi && !strings.Contains(lire("regles"), "198.51.100.7") {
				t.Error("adresse absente des règles")
			}
			if strings.Contains(string(sortie)+lire("options"), "JETONSECRET") {
				t.Error("adresse de lecture visible dans la sortie ou la ligne de commande")
			}
			if r := lire("recu"); !strings.Contains(r, `url = "`+jeton+"?plages=1&v=6&nom=") || !strings.Contains(r, "&bloques=0\"\n") {
				t.Errorf("demande : %s", r)
			}
		})
	}
}
