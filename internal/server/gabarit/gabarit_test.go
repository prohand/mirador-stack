// SPDX-License-Identifier: GPL-3.0-or-later

package gabarit

import (
	"strings"
	"testing"
	"text/template"
	"time"
)

type essai struct {
	Nom   string
	V     float64
	N     int
	Rien  any
	Liste []string
}

var donnees = essai{Nom: "nas <é> & co", V: 12.3456, N: 42, Liste: []string{"a", "b", "c"}}

// Un modèle ordinaire donne exactement le même texte qu'avant.
func TestMemeTexte(t *testing.T) {
	for _, txt := range []string{
		``, `texte seul`, `{{.Nom}} : {{.V}}`,
		`{{printf "%.1f %5d|%-5d|%05d %s %q %v %x %+d %%" .V .N .N .N .Nom .Nom .Liste .Nom .N}}`,
		`{{printf "%[2]s %[1]d %6.2f" .N .Nom .V}} {{printf "%d" .Nom}} {{printf "%s"}} {{printf "%v" .Rien}}`,
		`{{print .N .N "a" .N .Nom .V .Liste}} {{println .N "a" .Nom}}|`,
		`{{html .Nom}} {{js .Nom}} {{urlquery .Nom .N}} {{.Nom | html | printf "%s!"}}`,
		`{{range $i, $x := .Liste}}{{if $i}}, {{end}}{{$x}}{{else}}rien{{end}}`,
		`{{range .Liste}}{{if eq . "b"}}{{continue}}{{end}}{{.}}{{if eq . "c"}}{{break}}{{end}}{{end}}`,
		`{{range 3}}{{.}}{{end}}{{with .Nom}}{{.}}{{end}}{{$x := .Liste}}{{range $x}}{{.}}{{end}}`,
		`{{define "a"}}[{{.}}]{{end}}{{template "a" .Nom}}{{template "a" .N}}`,
	} {
		var att, got strings.Builder
		if err := template.Must(template.New("m").Parse(txt)).Execute(&att, donnees); err != nil {
			t.Fatalf("%s : %v", txt, err)
		}
		g, err := Lire("m", txt, "missingkey=error", BudgetMessage, nil)
		if err != nil {
			t.Fatalf("%s : %v", txt, err)
		}
		for range 2 { // deux rendus de suite
			got.Reset()
			if err := g.Rendre(&got, donnees); err != nil || got.String() != att.String() {
				t.Errorf("%s :\n%q, attendu\n%q (%v)", txt, got.String(), att.String(), err)
			}
		}
	}
}

type perdu struct{}

func (perdu) Write(p []byte) (int, error) { return len(p), nil }

// Travail borné : erreur rapide, sans remplir la mémoire.
func TestTravailBorne(t *testing.T) {
	double := `{{$x := "0123456789"}}` + strings.Repeat(`{{$x = print $x $x}}`, 40)
	for nom, txt := range map[string]string{
		"largeur":           `{{printf "%900000d" 1}}`,
		"précision":         `{{printf "%.900000f" .V}}`,
		"doublé":            double,
		"doublé printf":     `{{$x := "0123456789"}}` + strings.Repeat(`{{$x = printf "%[1]s%[1]s" $x}}`, 40),
		"échappé":           `{{$x := "&&&&&&&&&&"}}` + strings.Repeat(`{{$x = print $x $x | html}}`, 40),
		"boucle":            `{{range 1000000000}}{{end}}`,
		"boucles":           strings.Repeat(`{{range $.Liste}}`, 30) + strings.Repeat(`{{end}}`, 30),
		"boucle et texte":   `{{range 1000000000}}{{$y := printf "%900d" 1}}{{end}}`,
		"s'appelle":         `{{define "a"}}{{template "a" .}}{{template "a" .}}{{end}}{{template "a" .}}`,
		"boucle dans appel": `{{define "a"}}{{range 1000000000}}{{end}}{{end}}{{template "a" .}}`,
		"compteur appelé":   `{{range 1000000000}}{{_compter -5000}}{{end}}`,
	} {
		g, err := Lire("m", txt, "missingkey=error", BudgetMessage, nil)
		if err != nil {
			t.Fatalf("%s : %v", nom, err)
		}
		debut := time.Now()
		if err := g.Rendre(perdu{}, donnees); err == nil {
			t.Errorf("%s : accepté", nom)
		}
		if d := time.Since(debut); d > 5*time.Second {
			t.Errorf("%s : %s", nom, d)
		}
	}
}
