// SPDX-License-Identifier: GPL-3.0-or-later

package protocole

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// Filtres « sauf » et « qui a répondu » (SPEC § 599 et 602).
func TestFiltreSauf(t *testing.T) {
	l := DirectLigne{Site: "a.example.org", Methode: "GET", Chemin: "/wp-login.php", Code: 404, Duree: 0.9,
		Client: "203.0.113.66", Logiciel: "robot zgrab", Origine: OrigineProxy}
	for q, veut := range map[string]bool{
		"": true, "qui=proxy": true, "qui=muette": false, "qui=application": false, "qui=x": true,
		"sauf_logiciel=robots": false, "sauf_logiciel=outils,robot+zgrab": false, "sauf_logiciel=navigateurs": true,
		"sauf_client=203.0.113.66": false, "sauf_client=198.51.100.1,203.0.113.": false, "sauf_client=203.0.113.6": true,
		"sauf_client=198.51.100.1&sauf_client=203.0*": false, "sauf_site=b.example.org": true, "sauf_site=a.example.org": false,
		"sauf_codes=4XX": false, "sauf_codes=abc": true, "sauf_codes=500,404": false, "sauf_methode=get": false,
		"sauf_chemin=WP-": false, "sauf_chemin=,,": true, "codes=404&sauf_logiciel=robots": false, "codes=404&sauf_client=192.0.2.1": true,
	} {
		v, err := url.ParseQuery(q)
		if err != nil {
			t.Fatal(err)
		}
		f := LireFiltreDirect(v)
		if f.Accepte(&l) != veut {
			t.Errorf("%q : %v, voulu %v (%+v)", q, !veut, veut, f)
		}
		if g := LireEnteteFiltre(f.Texte()); g != f {
			t.Errorf("%q : aller-retour %+v, puis %+v", q, f, g)
		}
	}
	// Dix valeurs au plus, sans doublon ni caractère de contrôle.
	if s := LireSauf([]string{strings.Repeat("a,a,", 30) + "b\nc, d ,1,2,3,4,5,6,7,8,9"}, 20); strings.Count(s, ",") != SaufMax-1 || strings.ContainsAny(s, "\n") || strings.Contains(s, ", ") {
		t.Errorf("liste : %q", s)
	}
	// Un agent d'avant ignore « sauf » : le texte qu'il renvoie est différent,
	// le serveur sait qu'il reste à filtrer.
	if f := LireFiltreDirect(url.Values{"site": {"a"}, "sauf_client": {"b"}}); f.Texte() == (FiltreDirect{Site: "a"}).Texte() || f.Vide() {
		t.Error("filtre « sauf » confondu avec le filtre sans lui")
	}
	if !(FiltreDirect{}).Vide() || (FiltreDirect{Sauf: SaufDirect{Code: "404"}}).Vide() {
		t.Error("vide")
	}
}

func TestLigneOrigine(t *testing.T) {
	for _, l := range []DirectLigne{{Code: 502, T: 1, Origine: 9}, {Code: 502, T: 1, Origine: -1}, {Code: 502, T: 1, DureeApp: -1}, {Code: 502, T: 1, DureeApp: math.NaN()}, {Code: 502, T: 1, DureeApp: 1e7}} {
		if (&DirectWeb{Lignes: []DirectLigne{l}}).Valider() == nil || (&TraficWebErreurs{Lignes: []DirectLigne{l}}).Valider() == nil {
			t.Errorf("acceptée : %+v", l)
		}
	}
	// Serveur d'avant : il refuse un champ inconnu, donc rien de plus ne part.
	ls := []DirectLigne{{Code: 502, Origine: OrigineMuette, DureeApp: 1}}
	SansOrigine(ls)
	if b, _ := json.Marshal(ls); strings.Contains(string(b), "origine") || strings.Contains(string(b), "duree_app") {
		t.Errorf("envoyé quand même : %s", b)
	}
}

// Filtre trop long pour un en-tête : les agents en reçoivent une partie, jamais
// rien (ils enverraient des requêtes au hasard).
func TestFiltrePourAgents(t *testing.T) {
	var ips, chemins []string
	for i := range SaufMax {
		ips = append(ips, fmt.Sprintf("2001:db8:1234:5678:9abc:def0:1234:%04x", i))
		chemins = append(chemins, "/"+strings.Repeat("é", 100)+strconv.Itoa(i))
	}
	v := url.Values{"site": {"a.example.org"}, "sauf_client": {strings.Join(ips, ",")}, "sauf_logiciel": {"robots"}, "sauf_site": {"b.example.org"}}
	f := LireFiltreDirect(v)
	if s, entier := f.PourAgents(); !entier || LireEnteteFiltre(s) != f {
		t.Errorf("dix adresses IPv6 : entier %v, %d octets", entier, len(s))
	}
	v.Set("sauf_chemin", strings.Join(chemins, ","))
	s, entier := LireFiltreDirect(v).PourAgents()
	if g := LireEnteteFiltre(s); entier || g != f {
		t.Errorf("trop long : entier %v, %+v", entier, g)
	}
	if s, entier := LireFiltreDirect(url.Values{"chemin": {strings.Repeat("😀", 200)}}).PourAgents(); entier || s != "" {
		t.Errorf("trop long sans liste : entier %v, %d octets", entier, len(s))
	}
}
