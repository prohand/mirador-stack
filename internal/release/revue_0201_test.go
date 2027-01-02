// SPDX-License-Identifier: GPL-3.0-or-later

package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Bouton Release : après la préversion 0.6.0-rc1, la version 0.6.0 était
// refusée (« pas plus récente »). Le vrai morceau de release.yml est lancé
// dans un dépôt d'essai.
func TestReleaseApresPreversion(t *testing.T) {
	for _, outil := range []string{"bash", "git"} {
		if _, err := exec.LookPath(outil); err != nil {
			t.Skip(outil + " absent")
		}
	}
	brut, err := os.ReadFile("../../.github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	_, s, ok := strings.Cut(string(brut), "- name: Version, vérifications et tag\n")
	_, s, ok2 := strings.Cut(s, "        run: |\n")
	s, _, ok3 := strings.Cut(s, "\n\n")
	if !ok || !ok2 || !ok3 || !strings.Contains(s, "sort -V") {
		t.Fatal("étape « Version, vérifications et tag » introuvable")
	}
	for _, x := range []struct {
		tags, version, precedent string
		acceptee                 bool
	}{
		{"", "0.5.0", "", true},
		{"v0.5.0", "0.6.0-rc1", "v0.5.0", true},
		{"v0.5.0 v0.6.0-rc1", "0.6.0", "v0.6.0-rc1", true},
		{"v0.5.0 v0.6.0-rc1", "0.6.0-rc2", "v0.6.0-rc1", true},
		{"v0.5.0 v0.6.0-rc1 v0.6.0", "0.6.1", "v0.6.0", true},
		{"v0.5.0 v0.6.0-rc1 v0.6.0", "0.6.0-rc2", "", false},
		{"v0.9.0 v0.10.0", "0.9.1", "", false},
		{"v0.9.0 v0.10.0", "0.10.1", "v0.10.0", true},
		{"v0.6.0", "0.6.0", "", false},
	} {
		d := t.TempDir()
		git := func(args ...string) {
			t.Helper()
			cmd := exec.Command("git", append([]string{"-C", d, "-c", "user.name=essai", "-c", "user.email=essai@example.org", "-c", "commit.gpgsign=false"}, args...)...) // #nosec G204 -- dépôt d'essai
			if sortie, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v : %v\n%s", args, err, sortie)
			}
		}
		git("init", "-q")
		git("commit", "-q", "--allow-empty", "-m", "essai")
		for _, tag := range strings.Fields(x.tags) {
			git("tag", tag)
		}
		cmd := exec.Command("bash", "-c", s) // #nosec G204 -- étape du dépôt
		cmd.Dir = d
		cmd.Env = append(os.Environ(), "GITHUB_EVENT_NAME=workflow_dispatch", "GITHUB_REF=refs/heads/main", "GITHUB_REF_NAME=main",
			"SAISIE="+x.version, "GITHUB_OUTPUT="+filepath.Join(d, "sortie"), "GITHUB_STEP_SUMMARY="+filepath.Join(d, "resume"))
		dit, err := cmd.CombinedOutput()
		if (err == nil) != x.acceptee {
			t.Errorf("%s après « %s » : acceptée %v\n%s", x.version, x.tags, err == nil, dit)
		}
		if sortie, _ := os.ReadFile(filepath.Join(d, "sortie")); x.acceptee && !strings.Contains(string(sortie), "precedent="+x.precedent+"\n") { // #nosec G304 -- dossier du test
			t.Errorf("%s après « %s » : %s", x.version, x.tags, sortie)
		}
	}
}
