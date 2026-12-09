// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"mirador-stack/internal/heure"
	"mirador-stack/internal/server/flotte"
)

// SPEC § 167 : les valeurs figées par la migration 0049 se relisent sans
// erreur (sinon lireInterface retomberait en silence sur les nouveaux
// défauts, et l'installation en service changerait de fuseau).
func TestDefautsFigesLisibles(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "base", "migrations", "0049_defauts_neutres.sql"))
	if err != nil {
		t.Fatal(err)
	}
	json1 := regexp.MustCompile(`'(\{[^']*\})'`).FindAllStringSubmatch(string(b), -1)
	if len(json1) != 3 {
		t.Fatalf("%d valeurs JSON trouvées, 3 attendues", len(json1))
	}
	lire := func(s string, v any) {
		dec := json.NewDecoder(strings.NewReader(s))
		dec.DisallowUnknownFields()
		if err := dec.Decode(v); err != nil {
			t.Errorf("%s : %v", s, err)
		}
	}
	var r ReglagesInterface
	lire(json1[0][1], &r)
	if err := r.valider(); err != nil || r.Fuseau != "Europe/Paris" || r.PaysCarte != "FR" {
		t.Errorf("interface figée : %+v (%v)", r, err)
	}
	var f flotte.Fenetre
	lire(json1[1][1], &f)
	if err := f.Valider(); err != nil || f.Fuseau != "Europe/Paris" {
		t.Errorf("fenêtre figée : %+v (%v)", f, err)
	}
}

// Base neuve : fuseau du serveur, pas de pays prérempli.
func TestInterfaceDefautNeutre(t *testing.T) {
	r := interfaceDefaut()
	if r.Fuseau != heure.FuseauDefaut() || r.PaysCarte != "" {
		t.Errorf("défaut : %+v", r)
	}
	if err := r.valider(); err != nil {
		t.Error(err)
	}
}
