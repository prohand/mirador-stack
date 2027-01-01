// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"testing"
)

// Adresses avec un jeton dans la configuration des agents (SPEC § 590).
func TestExportAdressesAgents(t *testing.T) {
	a, b := nouveauBanc(t), nouveauBanc(t)
	a.machinesApprouvees(t, "web1")
	b.machinesApprouvees(t, "web1")
	doc := `{"checks":[{"type":"http","nom":"un","cible":"https://web1/etat?token=secret-de-test-1"},` +
		`{"type":"http","nom":"deux","cible":"https://web1/etat?token=secret-de-test-2"},{"type":"http","nom":"libre","cible":"https://web1/"}]}`
	for _, x := range []*banc{a, b} {
		x.executer(t, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('config_agent:defaut', ?, 0, 't')`, doc)
	}
	b.executer(t, `UPDATE reglages SET valeur = '{"checks":[{"type":"http","nom":"un","cible":"https://ailleurs/"}]}' WHERE cle = 'config_agent:defaut'`)
	cibles := func(x *banc) (l []string) {
		var v string
		if err := x.c.db.QueryRow(`SELECT valeur FROM reglages WHERE cle = 'config_agent:defaut'`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		var d struct{ Checks []struct{ Cible string } }
		if err := json.Unmarshal([]byte(v), &d); err != nil {
			t.Fatal(err)
		}
		for _, c := range d.Checks {
			l = append(l, c.Cible)
		}
		return l
	}
	ca, _ := a.premierAdmin("admin", mdpAdmin)
	cb, _ := b.premierAdmin("admin", mdpAdmin)
	_, yaml, _ := a.get(ca, "/settings/export.yaml")
	if strings.Contains(yaml, "secret-de-test") || strings.Count(yaml, "https://web1/etat…") != 2 || !strings.Contains(yaml, "https://web1/\n") {
		t.Errorf("export : %s", yaml[strings.Index(yaml, "config_agents:"):][:600])
	}
	importer := func(x *banc, fichier string) string {
		t.Helper()
		cl := ca
		if x == b {
			cl = cb
		}
		_, page := x.postFichier(cl, "/settings/import", url.Values{"csrf": {x.csrf(cl, "/settings/export")}, "parties": {"agents"}}, fichier)
		return page
	}
	// Même serveur : chaque adresse reprend son jeton.
	avant := cibles(a)
	pageContient(t, importer(a, yaml), []string{"configuration defaut : appliqué"}, []string{"configuration defaut : ÉCHEC"})
	if !slices.Equal(cibles(a), avant) {
		t.Errorf("adresses changées : %v", cibles(a))
	}
	// Autre serveur : on ne devine pas, rien n'est changé.
	pageContient(t, importer(b, yaml), []string{"configuration defaut : ÉCHEC — adresse avec un secret"}, nil)
	if l := cibles(b); !slices.Equal(l, []string{"https://ailleurs/"}) {
		t.Errorf("configuration changée malgré le refus : %v", l)
	}
}

func TestRendreAdresses(t *testing.T) {
	a, b, m := "https://h/p?token=a", "https://h/p?token=b", "https://h/p…"
	for _, c := range []struct {
		nom          string
		fichier, ici []string
		rendues      []string
		manque       bool
	}{
		{"une seule", []string{m}, []string{a}, []string{a}, false},
		{"deux, dans l'ordre", []string{m, "x", m}, []string{a, "x", b}, []string{a, "x", b}, false},
		{"deux ici, une dans le fichier", []string{m}, []string{a, b}, []string{m}, true},
		{"la même deux fois", []string{m, m, m}, []string{a, a}, []string{a, a, a}, false},
		{"inconnue ici", []string{m}, []string{"https://h/p"}, []string{m}, true},
		{"déjà coupée en base", []string{m}, []string{m}, []string{m}, false},
	} {
		r, manque := rendreAdresses(c.fichier, c.ici)
		if !slices.Equal(r, c.rendues) || slices.Contains(manque, true) != c.manque {
			t.Errorf("%s : %v %v", c.nom, r, manque)
		}
	}
}
