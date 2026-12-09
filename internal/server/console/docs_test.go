// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"mirador-stack/internal/i18n"
)

// Liens « En savoir plus » : la page existe dans les deux langues, et
// l'ancre aussi (sinon le lien ouvre le haut d'une longue page).
func TestLiensDocs(t *testing.T) {
	racine := filepath.Join("..", "..", "..", "docs")
	for fr, en := range docsAnglais {
		for _, p := range []string{fr, en} {
			if _, err := os.Stat(filepath.Join(racine, p)); err != nil {
				t.Errorf("page absente : docs/%s", p)
			}
		}
	}
	lien := regexp.MustCompile(`template "plus" "([^"]+)"`)
	_ = fs.WalkDir(fichiers, "gabarits", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, _ := fs.ReadFile(fichiers, p)
		for _, m := range lien.FindAllStringSubmatch(string(b), -1) {
			for _, l := range []i18n.Langue{i18n.FR, i18n.EN} {
				page, ancre, _ := strings.Cut(cheminDocs(l, m[1]), "#")
				texte, err := os.ReadFile(filepath.Join(racine, page))
				if err != nil {
					t.Errorf("%s : %s (%s) introuvable", p, page, l)
					continue
				}
				if ancre != "" && !strings.Contains(string(texte), `<a id="`+ancre+`"></a>`) {
					t.Errorf("%s : ancre %q absente de docs/%s", p, ancre, page)
				}
			}
		}
		return nil
	})
	if got := cheminDocs(i18n.EN, "aide.md#sondes"); got != "en/help.md#sondes" {
		t.Errorf("anglais : %q", got)
	}
	if got := cheminDocs(i18n.FR, "aide.md#sondes"); got != "aide.md#sondes" {
		t.Errorf("français : %q", got)
	}
}
