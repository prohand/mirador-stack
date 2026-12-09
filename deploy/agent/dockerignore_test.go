// SPDX-License-Identifier: GPL-3.0-or-later

package installagent

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestDockerignoreFichiersEmbarques : chaque fichier lu par //go:embed dans
// deploy/ et chaque fichier utilisé par le Dockerfile pour le MSI doit être
// autorisé (« !chemin ») dans .dockerignore. Sinon l'image du serveur ne se
// construit pas, et la CI de branche ne le voyait pas (release 0.7.0).
func TestDockerignoreFichiersEmbarques(t *testing.T) {
	brut, err := os.ReadFile("../../.dockerignore")
	if err != nil {
		t.Fatal(err)
	}
	autorises := map[string]bool{}
	for _, ligne := range strings.Split(string(brut), "\n") {
		if l := strings.TrimSpace(ligne); strings.HasPrefix(l, "!") {
			autorises[strings.TrimPrefix(l, "!")] = true
		}
	}

	// Fichiers nommés par //go:embed dans les paquets de deploy/.
	attendus := []string{"deploy/agent/construire-msi.sh", "deploy/agent/mirador-agent.wxs"}
	motif := regexp.MustCompile(`(?m)^//go:embed\s+(.+)$`)
	sources, _ := filepath.Glob("../*/*.go")
	for _, src := range sources {
		if strings.HasSuffix(src, "_test.go") {
			continue
		}
		code, err := os.ReadFile(src) // #nosec G304 -- fichiers du dépôt
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range motif.FindAllStringSubmatch(string(code), -1) {
			for _, nom := range strings.Fields(m[1]) {
				attendus = append(attendus, filepath.ToSlash(filepath.Join("deploy", filepath.Base(filepath.Dir(src)), nom)))
			}
		}
	}
	if len(attendus) < 5 {
		t.Fatalf("trop peu de fichiers trouvés : %v", attendus)
	}
	for _, f := range attendus {
		if !autorises[f] {
			t.Errorf(".dockerignore : « !%s » manquant (fichier nécessaire à l'image)", f)
		}
	}
}
