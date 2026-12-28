// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// SPEC § 507 : chaque titre de bloc a une icône, qui existe.
func TestIconesDesBlocs(t *testing.T) {
	morceaux, err := fichiers.ReadFile("gabarits/morceaux.html")
	if err != nil {
		t.Fatal(err)
	}
	existe := func(nom string) bool { return strings.Contains(string(morceaux), `<symbol id="i-`+nom+`"`) }
	for _, nom := range iconesTitres {
		if !existe(nom) {
			t.Errorf("icône %q inconnue", nom)
		}
	}
	for _, x := range motsPanneaux {
		if !existe(x.icone) {
			t.Errorf("icône %q inconnue", x.icone)
		}
	}
	for titre, nom := range map[string]string{"Température des disques": "temperature", "Processeur": "cpu", "Occupation des volumes": "disque", "Trafic par interface": "reseau", "Disk temperature": "temperature", "Memory per guest": "memoire", "Network errors": "reseau", "Charge de l'onduleur": "eclair", "Rules and lookups": "graphique", "Autre chose": "graphique"} {
		if x := string(iconePanneau(titre, "courbe")); !strings.Contains(x, `#i-`+nom+`"`) {
			t.Errorf("%s : %s", titre, x)
		}
	}
	// Pas des blocs : titres cachés, séparations entre des blocs, objet d'un mail ;
	// et les tuiles d'un tableau, dont l'icône est choisie par l'utilisateur.
	sans := []string{"masque-visuel", "titre-rangee", "titre-partie-regles", "mail-titre", ".P.Titre", "$g.Nom"}
	separations := map[string]bool{"machines.html": true, "integrations.html": true}
	titre, icone := regexp.MustCompile(`(?s)<h2[^>]*>.*?</h2>`), regexp.MustCompile(`\{\{ic(?:De [^"]*)? ?"([a-z-]*)"\}\}`)
	dejaPuce := regexp.MustCompile(`</svg></span>(\{\{end\}\})?\s*(<div[^>]*>\s*)*$`)
	n := 0
	err = fs.WalkDir(fichiers, "gabarits", func(chemin string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !strings.HasPrefix(chemin, "gabarits/pages/") && chemin != "gabarits/morceaux.html" {
			return nil // écran mural et page de statut publique : leur propre style
		}
		b, err := fichiers.ReadFile(chemin)
		if err != nil {
			return err
		}
	titres:
		for _, x := range titre.FindAllStringIndex(string(b), -1) {
			h := string(b[x[0]:x[1]])
			if m := icone.FindAllStringSubmatch(h, -1); m != nil {
				n++
				for _, i := range m {
					if !existe(i[1]) {
						t.Errorf("%s : icône %q inconnue", chemin, i[1])
					}
				}
				continue
			}
			if separations[d.Name()] || strings.Contains(h, "<svg") || dejaPuce.Match(b[:x[0]]) {
				continue
			}
			for _, s := range sans {
				if strings.Contains(h, s) {
					continue titres
				}
			}
			t.Errorf("%s : titre sans icône, écrire {{ic \"…\"}} : %s", chemin, h)
		}
		return nil
	})
	if err != nil || n < 300 {
		t.Errorf("%d titres vus, %v", n, err)
	}
	if x := string(iconeTitre("Pays", "graphique")); !strings.Contains(x, "#i-globe") || !strings.Contains(string(iconeTitre("Autre", "graphique")), "#i-graphique") || !strings.Contains(string(iconeBloc("attention")), "a-faire") {
		t.Error(x)
	}
}
