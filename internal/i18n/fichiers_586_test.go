// SPDX-License-Identifier: GPL-3.0-or-later

package i18n

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"path"
	"regexp"
	"testing"
)

// Un fichier de traduction par sujet, pas un par demande (SPEC § 586) : nom
// sans date ni numéro, et chaque texte écrit une seule fois. js.json est à
// part : les scripts ne lisent que lui.
func TestFichiersParSujet(t *testing.T) {
	noms, err := fs.Glob(fichiers, "en/*.json")
	if err != nil || len(noms) < 10 || len(noms) > 25 {
		t.Fatalf("%d fichiers de traduction (%v) : 25 au plus, un par sujet", len(noms), err)
	}
	reNom := regexp.MustCompile(`^[a-z_]+\.json$`)
	vus := map[string]string{}
	for _, nom := range noms {
		court := path.Base(nom)
		if !reNom.MatchString(court) {
			t.Errorf("%s : le nom d'un fichier dit son sujet, sans date ni numéro", court)
		}
		b, err := fs.ReadFile(fichiers, nom)
		if err != nil {
			t.Fatal(err)
		}
		// Lu morceau par morceau : une clé en double dans un fichier passe
		// inaperçue avec json.Unmarshal.
		d := json.NewDecoder(bytes.NewReader(b))
		if _, err := d.Token(); err != nil {
			t.Fatal(court, err)
		}
		dedans := map[string]bool{}
		for d.More() {
			cle, err := d.Token()
			if err != nil {
				t.Fatal(court, err)
			}
			if _, err := d.Token(); err != nil {
				t.Fatal(court, err)
			}
			k, _ := cle.(string)
			if dedans[k] {
				t.Errorf("%s : %q écrit deux fois", court, k)
			}
			dedans[k] = true
			if court == "js.json" {
				continue
			}
			if autre, la := vus[k]; la {
				t.Errorf("%q : dans %s et dans %s ; à garder dans commun.json", k, autre, court)
			}
			vus[k] = court
		}
	}
}
