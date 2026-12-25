// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"regexp"
	"strings"
	"testing"

	"mirador-stack/internal/i18n"
)

// Toutes les alertes livrées se lisent en anglais (revue du 25/12, n° 51) :
// le résumé et la description de chaque règle, remplis comme une vraie
// alerte, sont traduits en entier. Une règle ajoutée sans sa traduction, ou
// avec la seule clé « {{ $labels… }} » (jamais comparée au texte rempli),
// fait échouer ce test.
func TestReglesLivreesTraduites(t *testing.T) {
	reEtiquette := regexp.MustCompile(`\$labels\.(\w+)`)
	reSi := regexp.MustCompile(`if \$labels\.(\w+)`)
	// Mots qui n'existent qu'en français (pas « table », « port », « service »…).
	reFrancais := regexp.MustCompile(`(?i)[àâçéèêëîïôûùœ«»]|\b(le|la|les|un|une|des|du|de|et|ou|sur|dans|pas|plus|est|sont|depuis|pour|avec|par|en|voir|jours|heures|aucune?|moins|cette?|ses|vers|chez|puis|bien|lent|ligne|erreur)\b`)
	vues := 0
	verifier := func(regle, quoi, brut string, etiquettes map[string]string) {
		t.Helper()
		g, err := compilerModele(brut)
		if err != nil {
			t.Fatalf("%s, %s : %v", regle, quoi, err)
		}
		fr := remplir(g, brut, etiquettes, 12)
		en := i18n.Message(i18n.EN, fr)
		vues++
		if m := reFrancais.FindString(en); m != "" {
			t.Errorf("%s, %s : reste du français (« %s »)\n  fr : %s\n  en : %s", regle, quoi, m, fr, en)
		}
		for nom, v := range etiquettes {
			if strings.Contains(fr, v) && !strings.Contains(en, v) {
				t.Errorf("%s, %s : l'étiquette %s a disparu en anglais : %s", regle, quoi, nom, en)
			}
		}
	}
	for _, r := range ReglesMirador() {
		for quoi, brut := range map[string]string{"résumé": r.Resume, "description": r.Description} {
			if brut == "" {
				continue
			}
			// Deux passages : étiquettes toutes là, puis sans celles testées
			// par un « if » (« {{ if $labels.source }} (source : …){{ end }} »).
			for _, sans := range []bool{false, true} {
				si := map[string]bool{}
				for _, m := range reSi.FindAllStringSubmatch(brut, -1) {
					si[m[1]] = true
				}
				if sans && len(si) == 0 {
					continue
				}
				etiquettes := map[string]string{}
				for _, m := range reEtiquette.FindAllStringSubmatch(brut, -1) {
					if !sans || !si[m[1]] {
						etiquettes[m[1]] = "xv" + strings.ToLower(m[1][:1]) + "9"
					}
				}
				verifier(r.Nom, quoi, brut, etiquettes)
			}
		}
	}
	if vues < 150 {
		t.Errorf("%d textes vérifiés seulement : la liste des règles a changé de forme ?", vues)
	}
}
