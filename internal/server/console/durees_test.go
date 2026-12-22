// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/durees"
)

// Une seule écriture des durées (SPEC § 286) : aucun autre fichier du
// serveur ne met en forme « 2h 5m » ou « 2 h 05 » à la main.
func TestUneSeuleEcritureDesDurees(t *testing.T) {
	re := regexp.MustCompile(`%d ?(h|min|m|j) %0?2?d ?(m|min|s|h)?"|%d(j|h|m) `)
	err := filepath.WalkDir("..", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		b, err := os.ReadFile(p)
		if m := re.Find(b); m != nil {
			t.Errorf("%s : durée écrite à la main (%s), utiliser internal/durees", p, m)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Le navigateur écrit comme le serveur (01-base.js et graphes.js).
func TestDureesNavigateur(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node absent")
	}
	base, err := os.ReadFile("statique/js/01-base.js")
	if err != nil {
		t.Fatal(err)
	}
	graphes, err := os.ReadFile("statique/graphes.js")
	if err != nil {
		t.Fatal(err)
	}
	morceau := func(s, debut, fin string) string {
		_, s, ok := strings.Cut(s, debut)
		s, _, ok2 := strings.Cut(s, fin)
		if !ok || !ok2 {
			t.Fatalf("morceau introuvable : %q", debut)
		}
		return debut + s
	}
	script := "var EN = false, T = function (s) { return s; }; function dec(t) { return t.replace('.', ','); }\n" +
		morceau(string(base), "var dureeTexte", "// delaiFetch") + morceau(string(graphes), "function mesure(s)", "function echelle(") +
		"\nvar o = []; [0,40,60,185,3599,7200,7509,172000,172800,352800,34560000].forEach(function (s) { o.push(dureeTexte(s), dureePrecise(s)); });" +
		"[0,0.0004,0.003,0.045,0.9996,1.23,5,9.96,185,352800,-0.2].forEach(function (s) { o.push(mesure(s)); }); console.log(o.join('|'));"
	sortie, err := exec.Command(node, "-e", script).CombinedOutput() // #nosec G204 -- test
	if err != nil {
		t.Fatalf("%v\n%s", err, sortie)
	}
	var attendu []string
	for _, s := range []int{0, 40, 60, 185, 3599, 7200, 7509, 172000, 172800, 352800, 34560000} {
		d := time.Duration(s) * time.Second
		attendu = append(attendu, durees.Texte(d), durees.Precise(d))
	}
	for _, s := range []float64{0, 0.0004, 0.003, 0.045, 0.9996, 1.23, 5, 9.96, 185, 352800, -0.2} {
		attendu = append(attendu, durees.Mesure(s))
	}
	if g := strings.TrimSpace(string(sortie)); g != strings.Join(attendu, "|") {
		t.Errorf("navigateur : %s\nserveur :    %s", g, strings.Join(attendu, "|"))
	}
}
