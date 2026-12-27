// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestScriptMiradorParties : mirador.js est recollé à partir de ses
// parties (SPEC § 213). On vérifie :
//   - les parties sont numérotées sans trou ni doublon, la dernière est le
//     double envoi (son écouteur « submit » doit passer après les autres) ;
//   - chaque partie a l'en-tête de licence et la ligne « ===== js/… »
//     (pour retrouver le fichier depuis le navigateur) ;
//   - le fichier servi est bien le recollage, et les parties ne sont pas
//     servies une par une ;
//   - la syntaxe du script entier (node --check, si node est installé).
func TestScriptMiradorParties(t *testing.T) {
	es, err := fs.ReadDir(fichiers, dossierPartiesJS)
	if err != nil {
		t.Fatal(err)
	}
	reNom := regexp.MustCompile(`^(\d\d)-[a-z0-9-]+\.js$`)
	var noms []string
	for _, e := range es {
		if n := e.Name(); strings.HasSuffix(n, ".js") {
			noms = append(noms, n)
		}
	}
	if len(noms) < 2 {
		t.Fatalf("parties de mirador.js : %d", len(noms))
	}
	for i, n := range noms {
		m := reNom.FindStringSubmatch(n)
		if m == nil {
			t.Errorf("%s : nom attendu « NN-name.js »", n)
			continue
		}
		if want := fmt.Sprintf("%02d", i+1); m[1] != want {
			t.Errorf("%s : numéro %s attendu (pas de trou ni de doublon)", n, want)
		}
		b, _ := fs.ReadFile(fichiers, dossierPartiesJS+"/"+n)
		s := string(b)
		if !strings.HasPrefix(s, "// SPDX-License-Identifier: GPL-3.0-or-later\n") {
			t.Errorf("%s : en-tête de licence absent", n)
		}
		if i > 0 && !strings.Contains(s, "// ===== js/"+n+" : ") {
			t.Errorf("%s : ligne « // ===== js/%s : … » absente", n, n)
		}
		if !strings.HasSuffix(s, "\n") {
			t.Errorf("%s : doit finir par un saut de ligne (sinon collé à la partie suivante)", n)
		}
	}
	if !strings.HasSuffix(noms[len(noms)-1], "-double-submit.js") {
		t.Errorf("dernière partie : %s ; le double envoi doit rester en dernier", noms[len(noms)-1])
	}
	// Fichier servi = recollage, sans les commentaires (SPEC § 451) mais avec
	// le repère de chaque partie ; parties non servies.
	s := statiques["/static/mirador.js"]
	if s == nil || string(s.brut) != string(alleger("mirador.js", scriptMirador())) {
		t.Fatal("/static/mirador.js n'est pas le recollage des parties")
	}
	for _, n := range noms[1:] {
		if !strings.Contains(string(s.brut), "// ===== js/"+n+" : ") {
			t.Errorf("mirador.js : repère de %s absent", n)
		}
	}
	if !strings.HasPrefix(string(s.brut), licenceServie) || !strings.Contains(string(s.brut), "\"use strict\";") {
		t.Error("mirador.js : en-tête ou mode strict absent")
	}
	for k := range statiques {
		if strings.HasPrefix(k, "/static/js/") {
			t.Errorf("%s servi à part : les parties ne sont servies que recollées", k)
		}
	}
	// Syntaxe du script entier : une faute dans une partie casserait tout.
	node, err := exec.LookPath("node")
	if err != nil {
		t.Log("node absent : syntaxe non vérifiée")
		return
	}
	f := filepath.Join(t.TempDir(), "mirador.js")
	if err := os.WriteFile(f, s.brut, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, "--check", f).CombinedOutput(); err != nil { // #nosec G204 -- chemin de node trouvé par LookPath, fichier du test
		t.Errorf("node --check mirador.js : %v\n%s", err, out)
	}
}
