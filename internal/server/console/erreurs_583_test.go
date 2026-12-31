// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"

	"mirador-stack/internal/i18n"
)

// Une erreur montrée dans une page passe toujours par la traduction (SPEC
// § 583) : {{t .Erreur}}, jamais {{.Erreur}} seul, ni {{.}} dans un
// {{with .Erreur}}. Oubliée, elle reste en français dans l'interface anglaise,
// et ça ne se voit que le jour de la panne.
func TestErreursPasseesParLaTraduction(t *testing.T) {
	seule := regexp.MustCompile(`\{\{-? *\$?[\w.]*\.(Maj)?(Erreur|ErreurCVE|CertErreur|TestErreur|Echec) *-?\}\}`)
	avec := regexp.MustCompile(`\{\{-? *with \$?[\w.]*\.(Maj)?(Erreur|ErreurCVE|CertErreur|TestErreur|Echec) *-?\}\}`)
	vus := 0
	err := fs.WalkDir(os.DirFS("gabarits"), ".", func(chemin string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		brut, err := os.ReadFile("gabarits/" + chemin)
		if err != nil {
			return err
		}
		for i, ligne := range strings.Split(string(brut), "\n") {
			vus += strings.Count(ligne, "Erreur}}")
			for _, x := range seule.FindAllString(ligne, -1) {
				if x != "{{$v.Echec}}" { // maj.html : un nombre de machines
					t.Errorf("%s:%d : %s sans traduction", chemin, i+1, x)
				}
			}
			for _, p := range avec.FindAllStringIndex(ligne, -1) {
				bloc, _, _ := strings.Cut(ligne[p[1]:], "{{end}}")
				// Dans une adresse, c'est une clé, pas un texte.
				if strings.Contains(bloc, "{{.}}") && !strings.Contains(bloc, `={{.}}"`) {
					t.Errorf("%s:%d : %s suivi de {{.}} sans traduction", chemin, i+1, ligne[p[0]:p[1]])
				}
			}
		}
		return nil
	})
	if err != nil || vus < 10 {
		t.Fatalf("gabarits pas lus : %d erreurs vues, %v", vus, err)
	}
}

// Et chacun de ces messages a sa traduction, en entier.
func TestErreursTraduites(t *testing.T) {
	for fr, en := range map[string]string{
		"base GéoIP trop grosse":                                 "GeoIP database too large",
		"téléchargement : réponse 503":                           "download: response 503",
		"téléchargement : fichier trop gros":                     "download: file too large",
		"base GéoIP trop petite ou illisible":                    "GeoIP database too small or unreadable",
		"base supprimée pendant le téléchargement":               "database deleted during the download",
		"base des réseaux trop petite ou illisible":              "networks database too small or unreadable",
		"listes coupées pendant le téléchargement":               "lists turned off during the download",
		"liste trop grosse":                                      "list too large",
		"liste trop courte (3 adresses) : l'ancienne est gardée": "list too short (3 addresses): the previous one is kept",
		"liste.test : réponse 503":                               "liste.test: response 503",
		"failles exploitées (CISA) : liste.test : réponse 503":   "exploited vulnerabilities (CISA): liste.test: response 503",
		"réponse d'OSV : 3 résultats pour 5 questions":           "answer from OSV: 3 results for 5 questions",
		"trace : envoi : network is unreachable":                 "trace: sending: network is unreachable",
		"redirection refusée":                                    "redirection refused",
		"adresse non https":                                      "address is not https",
	} {
		if v := i18n.Message(i18n.EN, fr); v != en {
			t.Errorf("%q → %q, attendu %q", fr, v, en)
		}
	}
}
