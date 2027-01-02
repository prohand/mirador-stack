// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// La touche Entrée, dans un champ, active le PREMIER bouton d'envoi du
// formulaire. Ce bouton ne doit donc jamais être une action à confirmer, ni
// un raccourci qui laisse de côté la saisie (SPEC § 615) : « Activer l'envoi »
// ou « Rétablir les valeurs par défaut » partaient à la place d'« Enregistrer ».
func TestEntreeEnregistre(t *testing.T) {
	formulaire := regexp.MustCompile(`(?s)<form\b[^>]*method="post".*?</form>`)
	bouton := regexp.MustCompile(`\{\{template "entree-enregistre[^}]*\}\}|<button\b(?:\{\{.*?\}\}|[^>{]|\{)*>`)
	champ := regexp.MustCompile(`<input (?:[^>]*type="(?:text|password|search|number|url|email|time|date)"|name=)|<textarea|template "champs`)
	n := 0
	err := fs.WalkDir(fichiers, "gabarits", func(chemin string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(chemin, ".html") {
			return err
		}
		brut, err := fs.ReadFile(fichiers, chemin)
		if err != nil {
			return err
		}
		texte := string(brut)
		for _, r := range formulaire.FindAllStringIndex(texte, -1) {
			f := texte[r[0]:r[1]]
			var envois []string
			for _, b := range bouton.FindAllString(f, -1) {
				if !strings.Contains(b, `type="button"`) {
					envois = append(envois, b)
				}
			}
			if len(envois) < 2 || !champ.MatchString(f) {
				continue
			}
			n++
			if b := envois[0]; strings.Contains(b, "formnovalidate") || strings.Contains(b, "data-confirmer") || strings.Contains(b, "danger") {
				t.Errorf("%s, ligne %d : Entrée active « %s »", chemin, 1+strings.Count(texte[:r[0]], "\n"), b)
			}
		}
		return nil
	})
	if err != nil || n < 15 {
		t.Errorf("%d formulaires regardés, %v", n, err)
	}
}
