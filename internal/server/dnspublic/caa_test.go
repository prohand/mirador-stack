// SPDX-License-Identifier: GPL-3.0-or-later

package dnspublic

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func ligneCAA(mot, valeur string) []byte {
	return append([]byte{0, byte(len(mot))}, mot+valeur...)
}

func TestCAA(t *testing.T) {
	const absent = "absent : toutes les autorités peuvent"
	for _, x := range []struct {
		nom, domaine string
		dns          map[string][][]byte
		etat, texte  string
		detail       string
	}{
		{"absent", "example.org", nil, "", absent, ""},
		{"une", "example.org", map[string][][]byte{"example.org": {ligneCAA("issue", "letsencrypt.org; validationmethods=dns-01"), ligneCAA("ISSUE", " Sectigo.com "), ligneCAA("iodef", "mailto:x@example.org")}}, OK, "autorités limitées", "letsencrypt.org, sectigo.com"},
		{"aucune", "example.org", map[string][][]byte{"example.org": {ligneCAA("issue", ";")}}, OK, "aucune autorité n'a le droit", AucuneAutorite},
		{"contact seul", "example.org", map[string][][]byte{"example.org": {ligneCAA("iodef", "mailto:x@example.org"), {0}, {0, 200, 'a'}}}, Attention, "présent, mais aucune ligne « issue » : toutes les autorités peuvent", ""},
		{"étoile seule", "example.org", map[string][][]byte{"example.org": {ligneCAA("issuewild", "letsencrypt.org")}}, Attention, "présent, mais aucune ligne « issue » : toutes les autorités peuvent", ""},
		{"hérité", "a.b.example.org", map[string][][]byte{"example.org": {ligneCAA("issue", "pki.goog")}}, OK, "autorités limitées", "pki.goog"},
		{"le plus proche", "a.example.org", map[string][][]byte{"a.example.org": {ligneCAA("issue", "digicert.com")}, "example.org": {ligneCAA("issue", "pki.goog")}}, OK, "autorités limitées", "digicert.com"},
		{"pas plus haut que le domaine", "example.co.uk", map[string][][]byte{"co.uk": {ligneCAA("issue", "x.uk")}}, "", absent, ""},
		{"panne", "a.example.org", map[string][][]byte{"example.org": {nil}}, "", pasDeReponse, ""},
	} {
		s := &Suivi{Question: func(_ context.Context, nom string, g dnsmessage.Type) ([][]byte, error) {
			if g != typeCAA {
				t.Fatalf("question %v", g)
			}
			if l := x.dns[nom]; len(l) == 1 && l[0] == nil {
				return nil, errors.New("panne")
			}
			return x.dns[nom], nil
		}}
		if p := s.caa(t.Context(), x.domaine); p.Etat != x.etat || p.Texte != x.texte || p.Detail != x.detail {
			t.Errorf("%s : %+v", x.nom, p)
		}
	}
	if l, ok := (Domaine{CAA: Point{Etat: OK, Detail: AucuneAutorite}}).Autorites(); l != nil || !ok {
		t.Error("aucune autorité")
	}
	if l, _ := (Domaine{CAA: Point{Etat: OK, Detail: "a.org, b.org"}}).Autorites(); strings.Join(l, "+") != "a.org+b.org" {
		t.Errorf("%v", l)
	}
}

// Une autorité ajoutée au CAA est un changement du DNS comme un autre.
func TestCAAChange(t *testing.T) {
	t0 := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	un := func(avant Domaine, valeurs ...string) Domaine {
		var l [][]byte
		for _, v := range valeurs {
			l = append(l, ligneCAA("issue", v))
		}
		return Domaine{CAA: lireCAA(l)}.comparer(avant, nil, t0)
	}
	a := un(Domaine{}, "letsencrypt.org")
	b := un(a, "letsencrypt.org", "pirate.example")
	if len(a.Changements) != 0 || len(b.Changements) != 1 || b.Changements[0].Quoi != "CAA" || !strings.Contains(b.Changements[0].Apres, "pirate.example") {
		t.Errorf("%+v / %+v", a.Changements, b.Changements)
	}
}

func FuzzCAA(f *testing.F) {
	f.Add(ligneCAA("issue", "letsencrypt.org"))
	f.Add([]byte{0, 255})
	f.Fuzz(func(t *testing.T, b []byte) {
		if p := lireCAA([][]byte{b}); p.Texte == "" || len(p.Detail) > 1000 {
			t.Fatalf("%+v", p)
		}
	})
}

// Un CAA incomplet ne compte pas dans les protections des mails.
func TestCAAHorsMails(t *testing.T) {
	d := Domaine{CAA: Point{Etat: Attention, Texte: "x"}}
	if g, l := d.Faibles(nil); g != "" || len(l) > 0 {
		t.Errorf("%q %v", g, l)
	}
	d.SPF = Point{Etat: Erreur, Texte: "y"}
	if g, l := d.Faibles(nil); g != Erreur || len(l) != 1 {
		t.Errorf("%q %v", g, l)
	}
}
