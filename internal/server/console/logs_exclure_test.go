// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/motifs"
)

// Champ « Exclure » (SPEC § 341).
func TestLireExclusions(t *testing.T) {
	for entree, attendu := range map[string]string{
		`health ping`:            `health ping`,
		`health, ping`:           `health ping`,
		`"GET /health" 10.0.0.5`: `"GET /health" 10.0.0.5`,
		`back*`:                  `"back*"`,
		`" " * -- ""`:            ``,
		`"pas fermé`:             `"pas fermé"`,
	} {
		if s := ecrireExclusions(lireExclusions(entree)); s != attendu {
			t.Errorf("%q : %q, attendu %q", entree, s, attendu)
		}
	}
	for entree, attendu := range map[string][2]string{
		`nginx -health`:                {`nginx`, `health`},
		`-"GET /ping" nginx -10.0.0.5`: {`nginx`, `"GET /ping" 10.0.0.5`},
		`dhcp-lan --option - -`:        {`dhcp-lan --option - -`, ``},
		`"a -b" c`:                     {`"a -b" c`, ``},
		`"pas -fermé`:                  {`"pas -fermé`, ``},
	} {
		q, sans := separerExclusions(entree)
		if s := ecrireExclusions(sans); q != attendu[0] || s != attendu[1] {
			t.Errorf("%q : %q et %q", entree, q, s)
		}
	}
}

func TestExclureMessage(t *testing.T) {
	for msg, attendu := range map[string]string{
		"Connexion de alice depuis 10.0.0.5 port 4242": "Connexion de alice depuis * port",
		`{"msg":"requête servie","duree":12}`:          "{*msg*:*requête servie*,*duree*:*}",
		"12 34 ok":                                     "", // trop peu de texte : tout partirait
	} {
		if s := texteAExclure(motifs.Segments(msg)); s != attendu {
			t.Errorf("%q : %q", msg, s)
		}
	}
	if s := texteAExclure(motifs.Segments(strings.Repeat("é", 300))); len(s) != motifExcluMax {
		t.Errorf("%d octets", len(s))
	}
	v := parametresLogs(url.Values{"q": {"nginx -health"}, "exclure": {"ping"}, "sans": {"host:nas"}, "motif": {"x"}})
	f, err := lireFiltresLogs(v, time.Now())
	if err != nil || f.Mots != "nginx" || len(f.Sans) != 2 {
		t.Fatalf("%+v %v", f, err)
	}
	u, _ := url.Parse(lienExclureMessage(v, f, motifs.Segments("Connexion refusée 12")))
	if w := u.Query(); w.Get("exclure") != `ping health "Connexion refusée"` || w.Has("motif") || w.Get("sans") != "host:nas" {
		t.Errorf("lien : %v", w)
	}
	r := f.requete(1)
	if len(r.SansMots) != 2 || len(r.SansTextes) != 0 {
		t.Errorf("requête : %+v", r)
	}
	var retirer string
	for _, p := range pastilles(v, f) {
		if p.Exclu && p.Valeur == "ping" {
			retirer = p.Lien
		}
	}
	if !strings.Contains(retirer, "exclure=health&") {
		t.Errorf("pastille : %s", retirer)
	}
	for _, mauvais := range []string{strings.Repeat("a ", 11), strings.Repeat("x", exclureMaxLen+1)} {
		if _, err := lireFiltresLogs(url.Values{"exclure": {mauvais}}, time.Now()); err == nil {
			t.Error("trop d'exclusions acceptées")
		}
	}
	if s, err := nettoyerRequete("exclure=ping&q=a"); err != nil || s != "exclure=ping&q=a" {
		t.Errorf("recherche enregistrée : %q %v", s, err)
	}
}
