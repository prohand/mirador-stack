// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// TestDeuxPointsTraduits : un « : » écrit en dur après un texte garde son
// espace en anglais (« Display : by site ») ; il passe par {{t " : "}}
// (SPEC § 292).
func TestDeuxPointsTraduits(t *testing.T) {
	enDur := regexp.MustCompile(`\}\}(</[a-z]+>)? : `)
	err := fs.WalkDir(fichiers, "gabarits", func(chemin string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		brut, err := fs.ReadFile(fichiers, chemin)
		if err != nil {
			return err
		}
		for i, ligne := range strings.Split(string(brut), "\n") {
			if m := enDur.FindString(ligne); m != "" {
				t.Errorf(`%s:%d : « %s » en dur, écrire {{t " : "}}`, chemin, i+1, m)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestPageIntrouvableAide : la page 404 explique et propose la recherche,
// en français et en anglais (SPEC § 292).
func TestPageIntrouvableAide(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	verifier := func(attendus ...string) {
		t.Helper()
		code, corps, _ := b.get(cl, "/nulle-part")
		if code != http.StatusNotFound {
			t.Errorf("code %d", code)
		}
		_, page, _ := strings.Cut(corps, "<main>")
		for _, a := range append(attendus, "data-aller", `href="/"`) {
			if !strings.Contains(page, a) {
				t.Errorf("absent de la page 404 : %s", a)
			}
		}
	}
	verifier("Chercher une machine ou une page")
	b.post(cl, "/account/language", url.Values{"csrf": {b.csrf(cl, "/account")}, "langue": {"en"}, "retour": {"/"}})
	verifier("Search for a machine or a page")
}

// TestFinitions292 : styles et script des derniers défauts relevés.
func TestFinitions292(t *testing.T) {
	for fichier, regles := range map[string][]string{
		"statique/mirador.css": {
			".regles-hist pre { white-space: pre-wrap; overflow-wrap: anywhere;",
			".ipam-adresses .ipam-note input { width: 9em; }",
			".page-flux .cc-plus > summary span:first-child { color: var(--accent-texte);",
			"@media (max-width: 380px) {",
		},
		"statique/js/02-sidebar.js": {"barre.scrollTop += cache"},
	} {
		brut, err := fs.ReadFile(fichiers, fichier)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range regles {
			if !strings.Contains(string(brut), r) {
				t.Errorf("%s : règle absente : %s", fichier, r)
			}
		}
	}
}
