// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"mirador-stack/internal/i18n"
)

// Règles d'écriture des pages (SPEC § 535). Un texte trop long : garder une
// ou deux phrases, et mettre le reste dans un volet « En savoir plus ».
const longueurMaxTexte = 200

// motsAbandonnes : mot remplacé → mot à écrire.
var motsAbandonnes = []struct {
	motif *regexp.Regexp
	mieux string
}{
	{regexp.MustCompile(`(?i)\btokens?\b`), "jeton"},
	{regexp.MustCompile(`(?i)\bexportateurs?\b`), "exporteur"},
	{regexp.MustCompile(`(?i)\be-mails?\b`), "mail"},
	{regexp.MustCompile(`(?i)\bsourdine\b`), "silence"},
	{regexp.MustCompile(`(?i)\binhibitions?\b`), "règle de silence"},
	{regexp.MustCompile(`(?i)épingl`), "« retenir » (certificat) ou « toujours suivre » (machine)"},
	{regexp.MustCompile(`(?i)\beffac`), "« supprimer » (pour de bon) ou « retirer » (d'une liste)"},
	{regexp.MustCompile(`(?:^|[\s(«])mirador(?:$|[\s,;:!?)»]|\.(?:$|\s))`), "Mirador, avec sa majuscule (SPEC § 551)"},
	{regexp.MustCompile(`SPEC §`), "rien : c'est pour le code"},
}

// Exceptions : « Effacer » vide un filtre ; un journal Windows est « effacé »
// (mot de Windows) ; noms écrits par d'autres logiciels.
var textesPermis = map[string]bool{
	"Effacer": true, "Tout effacer": true, "Journal effacé": true, "Journal de sécurité effacé": true,
	"Jeton (Token) : celui ci-dessus": true,
	"Le jeton peut aussi être envoyé dans l'en-tête « Authorization: Bearer <jeton> », avec l'adresse /hook/ seule (HetrixTools : « Webhook Authentication Token »).": true,
}

var (
	texteGabarit = regexp.MustCompile(`\btf? ("(?:[^"\\]|\\.)*")`)
	texteGo      = regexp.MustCompile(`"(?:[^"\\\n]|\\.)*"`)
)

func verifierTexte(t *testing.T, ou, texte string, page bool) {
	t.Helper()
	if n := utf8.RuneCountInString(texte); page && n > longueurMaxTexte {
		t.Errorf("%s : texte de %d caractères (%d au plus), à raccourcir : %q", ou, n, longueurMaxTexte, texte)
	}
	if textesPermis[texte] {
		return
	}
	for _, m := range motsAbandonnes {
		if m.motif.MatchString(texte) {
			t.Errorf("%s : mot abandonné, écrire %s : %q", ou, m.mieux, texte)
		}
	}
}

func TestTextesDesPages(t *testing.T) {
	vus := 0
	// Pages : tous les textes, longueur et mots.
	err := fs.WalkDir(os.DirFS("."), "gabarits", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(p) != ".html" {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, m := range texteGabarit.FindAllStringSubmatch(string(b), -1) {
			texte, err := strconv.Unquote(m[1])
			if err != nil {
				t.Errorf("%s : %v", p, err)
				continue
			}
			vus++
			verifierTexte(t, p, texte, true)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// Code et scripts : les textes traduits (donc montrés), les mots seulement.
	// Les règles d'alerte n'en sont pas : leur texte est déjà dans les bases.
	err = filepath.WalkDir("..", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "alertes" {
				return filepath.SkipDir
			}
			return nil
		}
		if ext := filepath.Ext(p); ext != ".go" && ext != ".js" || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, m := range texteGo.FindAllString(string(b), -1) {
			if texte, err := strconv.Unquote(m); err == nil && texte != "" && i18n.T(i18n.EN, texte) != texte && strings.ContainsAny(texte, " éèà") {
				vus++
				verifierTexte(t, p, texte, false)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if vus < 4000 {
		t.Errorf("%d textes vus seulement : la lecture des pages ne marche plus", vus)
	}
}
