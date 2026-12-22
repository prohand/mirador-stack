// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"html"
	"math"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"mirador-stack/internal/server/flotte"
	essais "mirador-stack/internal/sondes"
)

// Retour du 23/12 (SPEC § 301) : la courbe d'une sonde se survole et se
// zoome (graphes.js), avec le seuil « lente » réglé pour cette sonde.
func TestFicheSondeCourbeInteractive(t *testing.T) {
	b := nouveauBanc(t)
	if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, type, cree_le, vu_le) VALUES ('lan', 'approuvee', 'collecteur', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	liste := []essais.Sonde{
		{Nom: "PING", Type: essais.Ping, Cible: "192.168.1.8", Depuis: "lan"},
		{Nom: "Site", Type: essais.HTTP, Cible: "http://site/", Depuis: "lan", Lente: "300ms"},
		{Nom: "Espacee", Type: essais.TCP, Cible: "192.168.1.8:22", Depuis: "lan", Intervalle: "30m"},
	}
	if err := flotte.EnregistrerSondes(t.Context(), b.c.db, liste, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	b.metriquesSimulees(t, []serieTest{
		{[]string{"__name__", "mirador_sonde_duree_secondes", "instance", "lan", "sonde", "PING"}, constante(0.0004)},
		{[]string{"__name__", "mirador_sonde_duree_secondes", "instance", "lan", "sonde", "Site"}, constante(0.25)},
		{[]string{"__name__", "mirador_sonde_duree_secondes", "instance", "lan", "sonde", "Espacee"}, func(k int) float64 {
			if k%60 == 0 { // un essai toutes les 30 min
				return 0.002
			}
			return math.NaN()
		}},
	})
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	reJSON := regexp.MustCompile(`data-courbe="apercu"[^>]* data-json="([^"]*)"`)
	for _, c := range []struct {
		nom, texte    string
		valeur, seuil float64
	}{{"PING", "« lente » : 1 s", 0.0004, 1}, {"Site", "« lente » : 300 ms", 0.25, 0.3}, {"Espacee", "« lente » : 1 s", 0.002, 1}} {
		code, corps, _ := b.get(cl, "/probes/"+c.nom)
		if code != http.StatusOK {
			t.Fatalf("%s : %d", c.nom, code)
		}
		if !strings.Contains(corps, "graphes.js") || !strings.Contains(corps, "uPlot.iife.min.js") {
			t.Errorf("%s : scripts des courbes absents", c.nom)
		}
		if !strings.Contains(html.UnescapeString(corps), c.texte) {
			t.Errorf("%s : seuil %q pas écrit", c.nom, c.texte)
		}
		m := reJSON.FindStringSubmatch(corps)
		if m == nil {
			t.Fatalf("%s : courbe absente", c.nom)
		}
		var d jsonCourbe
		if err := json.Unmarshal([]byte(html.UnescapeString(m[1])), &d); err != nil {
			t.Fatal(err)
		}
		if d.Unite != "s" || len(d.Series) != 1 || d.Series[0].Nom != "Temps de réponse" || len(d.Series[0].V) != len(d.X) {
			t.Fatalf("%s : courbe %+v", c.nom, d)
		}
		if d.Seuil == nil || *d.Seuil != c.seuil {
			t.Errorf("%s : seuil %v, attendu %v", c.nom, d.Seuil, c.seuil)
		}
		// Un trait continu, du premier essai au dernier.
		bons, trous, vue := 0, 0, false
		for _, v := range d.Series[0].V {
			switch {
			case v != nil && *v == c.valeur:
				bons, vue = bons+1, true
			case vue:
				trous++
			}
		}
		if bons < 20 || trous > 1 {
			t.Errorf("%s : %d mesures, %d trous", c.nom, bons, trous)
		}
	}
}
