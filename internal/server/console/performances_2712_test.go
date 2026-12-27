// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"compress/gzip"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Commentaires retirés des fichiers servis (SPEC § 451) : rien d'autre ne
// change, et un cas douteux laisse le fichier tel quel.
func TestAlleger(t *testing.T) {
	css := "/* titre */\n:root { --a: 1px; }\n\n  .b::before { content: \"/* pas un commentaire */\"; }\n.c{margin:0/* x */1px}\n"
	b, ok := allegerCSS([]byte(css))
	if want := ":root { --a: 1px; }\n.b::before { content: \"/* pas un commentaire */\"; }\n.c{margin:0 1px}\n"; !ok || string(b) != want {
		t.Errorf("css : %q (%v)", b, ok)
	}
	for _, mal := range []string{"a{} /* pas fermé", `a{content:"pas fermé}`} {
		if _, ok := allegerCSS([]byte(mal)); ok {
			t.Errorf("css abîmé accepté : %q", mal)
		}
	}
	js := "// tête\n(function () {\n  var u = \"http://x\"; // fin de ligne\n\n  // seul\n  return u;\n})();\n"
	b, ok = allegerJS([]byte(js))
	if want := "(function () {\nvar u = \"http://x\"; // fin de ligne\nreturn u;\n})();\n"; !ok || string(b) != want {
		t.Errorf("js : %q (%v)", b, ok)
	}
	for _, mal := range []string{"var a = `\n// texte\n`;", "var a = \"x\\\n// texte\";"} {
		if _, ok := allegerJS([]byte(mal)); ok {
			t.Errorf("texte sur plusieurs lignes accepté : %q", mal)
		}
	}
	// Les vrais fichiers sont bien allégés (un « ` » ajouté un jour dans un
	// script le ferait repasser en entier, sans bruit).
	for nom := range aAlleger {
		s := statiques["/static/"+nom]
		if s == nil {
			t.Errorf("%s : absent", nom)
			continue
		}
		if !strings.HasPrefix(string(s.brut), licenceServie) {
			t.Errorf("%s : servi avec ses commentaires", nom)
		}
	}
	entier := scriptMirador()
	if servi := statiques["/static/mirador.js"].brut; len(servi)*4 > len(entier)*3 {
		t.Errorf("mirador.js : %d octets servis sur %d", len(servi), len(entier))
	}
}

// Le tracé raccourci de la carte passe par les mêmes points, au dixième.
func TestRaccourcirChemin(t *testing.T) {
	if got := raccourcirChemin("M10.0 20.5L10.4 20.3L10.4 21.0ZM1.0 2.0L0.5 2.0Z"); got != "M10 20.5l.4-.2 0 .7ZM1 2l-.5 0Z" {
		t.Errorf("tracé : %q", got)
	}
	reNombre := regexp.MustCompile(`-?(\d+(\.\d)?|\.\d)`)
	avant, apres := 0, 0
	for _, p := range paysCarte {
		long := reprojeterChemin(p.D)
		court := raccourcirChemin(long)
		avant, apres = avant+len(long), apres+len(court)
		var pts [][2]int
		for _, m := range reCommandeSVG.FindAllStringSubmatch(long, -1) {
			if m[0] != "Z" {
				x, _ := strconv.ParseFloat(m[2], 64)
				y, _ := strconv.ParseFloat(m[3], 64)
				pts = append(pts, [2]int{int(math.Round(x * 10)), int(math.Round(y * 10))})
			}
		}
		// Relecture du tracé court : « M » absolu, « l » relatifs.
		var lus [][2]int
		for _, morceau := range strings.Split(court, "M")[1:] {
			nb := reNombre.FindAllString(morceau, -1)
			x, y := 0, 0
			for i := 0; i+1 < len(nb); i += 2 {
				dx, _ := strconv.ParseFloat(nb[i], 64)
				dy, _ := strconv.ParseFloat(nb[i+1], 64)
				x, y = x+int(math.Round(dx*10)), y+int(math.Round(dy*10))
				lus = append(lus, [2]int{x, y})
			}
		}
		if len(lus) != len(pts) {
			t.Fatalf("%s : %d points, %d attendus", p.Code, len(lus), len(pts))
		}
		for i := range pts {
			if lus[i] != pts[i] {
				t.Fatalf("%s, point %d : %v, attendu %v", p.Code, i, lus[i], pts[i])
			}
		}
	}
	if apres*10 > avant*7 {
		t.Errorf("carte : %d octets sur %d", apres, avant)
	}
}

// Une courbe est compressée par les compresseurs partagés des pages, une
// seule fois.
func TestCourbeCompresseePartagee(t *testing.T) {
	un := 1.5
	d := jsonCourbe{Unite: "%", X: make([]int64, 500), Series: []jsonSerie{{Nom: "a", V: make([]*float64, 500)}}}
	d.Series[0].V[3] = &un
	r := httptest.NewRequest(http.MethodGet, "/x", nil)
	r.Header.Set("Accept-Encoding", "gzip")
	w := httptest.NewRecorder()
	g := avecCompression(w, r)
	ecrireCourbe(&req{w: g, r: r}, d)
	g.fin()
	if e := w.Result().Header.Values("Content-Encoding"); len(e) != 1 || e[0] != "gzip" {
		t.Fatalf("Content-Encoding : %v", e)
	}
	zr, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	var lu jsonCourbe
	if err := json.NewDecoder(zr).Decode(&lu); err != nil || len(lu.X) != 500 || lu.Series[0].V[3] == nil || *lu.Series[0].V[3] != un || lu.Series[0].V[4] != nil {
		t.Errorf("relu : %v", err)
	}
}
