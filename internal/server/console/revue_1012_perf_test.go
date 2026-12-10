// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// Tests de la revue de l'interface du 10/12 (SPEC § 182), partie
// légèreté : cache des fichiers statiques, compression des pages, scripts
// chargés seulement là où ils servent.

// getAvec : GET avec des en-têtes choisis ; le corps est rendu tel que
// reçu (pas de décompression automatique quand Accept-Encoding est posé).
func (b *banc) getAvec(c *http.Client, chemin string, entetes ...string) (*http.Response, []byte) {
	b.t.Helper()
	r, _ := http.NewRequest(http.MethodGet, b.srv.URL+chemin, nil)
	for i := 0; i+1 < len(entetes); i += 2 {
		r.Header.Set(entetes[i], entetes[i+1])
	}
	resp, err := c.Do(r)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	corps, _ := io.ReadAll(resp.Body)
	return resp, corps
}

// --- A2 : cache des fichiers statiques ------------------------------------------------

func TestCacheStatiques(t *testing.T) {
	if cacheStatique("abc", "abc") != "public, max-age=31536000, immutable" || cacheStatique("", "abc") != "no-cache" ||
		cacheStatique("vieux", "abc") != "no-cache" || cacheStatique("", "") != "no-cache" {
		t.Fatal("cacheStatique")
	}
	b := nouveauBanc(t)
	cl := b.client()
	js := adresseStatique("mirador.js") // /static/mirador.js?v=…
	ver := js[strings.Index(js, "?v=")+3:]
	for _, c := range []struct{ chemin, attendu string }{
		{js, "public, max-age=31536000, immutable"},
		{"/static/mirador.js", "no-cache"},
		{"/static/mirador.js?v=000000000000", "no-cache"},
	} {
		resp, _ := b.getAvec(cl, c.chemin)
		if got := resp.Header.Get("Cache-Control"); got != c.attendu {
			t.Errorf("%s : Cache-Control %q, attendu %q", c.chemin, got, c.attendu)
		}
	}
	// Revalidation (304) : la durée de garde part aussi (avant : le
	// « no-store » de toute l'interface).
	resp, _ := b.getAvec(cl, js, "If-None-Match", `"`+ver+`"`)
	if resp.StatusCode != http.StatusNotModified || resp.Header.Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Errorf("304 : %d %q", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
	// Polices liées depuis la feuille de style : versionnées elles aussi.
	_, css := b.getAvec(cl, adresseStatique("mirador.css"))
	police := adresseStatique("polices/inter-400.woff2")
	if !strings.Contains(string(css), `url("`+police+`")`) || strings.Contains(string(css), `inter-400.woff2")`) {
		t.Errorf("feuille de style : police non versionnée (%s attendu)", police)
	}
	if resp, _ := b.getAvec(cl, police); resp.Header.Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Errorf("police versionnée : %q", resp.Header.Get("Cache-Control"))
	}
}

// --- A3 : compression des pages ----------------------------------------------------------

func TestCompressionPages(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	// Navigateur qui accepte gzip : page compressée, Vary posé.
	resp, brut := b.getAvec(cl, "/rules", "Accept-Encoding", "gzip, deflate, br")
	if resp.Header.Get("Content-Encoding") != "gzip" || !strings.Contains(resp.Header.Get("Vary"), "Accept-Encoding") {
		t.Fatalf("/rules : Content-Encoding %q, Vary %q", resp.Header.Get("Content-Encoding"), resp.Header.Get("Vary"))
	}
	zr, err := gzip.NewReader(bytes.NewReader(brut))
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(zr)
	if !strings.Contains(string(page), "</html>") || len(brut)*3 > len(page) {
		t.Errorf("/rules : %d octets compressés pour %d", len(brut), len(page))
	}
	// Sans gzip (ou gzip refusé) : page telle quelle.
	for _, ae := range []string{"identity", "gzip;q=0"} {
		resp, brut = b.getAvec(cl, "/rules", "Accept-Encoding", ae)
		if resp.Header.Get("Content-Encoding") != "" || !bytes.Contains(brut, []byte("</html>")) {
			t.Errorf("Accept-Encoding %q : compressé", ae)
		}
	}
	// Fragment rechargé : compressé aussi.
	resp, _ = b.getAvec(cl, "/fragments/home", "Accept-Encoding", "gzip", "X-Requested-With", "mirador")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Encoding") != "gzip" {
		t.Errorf("fragment : %d %q", resp.StatusCode, resp.Header.Get("Content-Encoding"))
	}
	// Petite réponse (moins de 1 Kio) : pas compressée.
	resp, _ = b.getAvec(cl, "/rules/edit", "Accept-Encoding", "gzip")
	if resp.Header.Get("Content-Encoding") != "" && resp.ContentLength >= 0 && resp.ContentLength < seuilGzip {
		t.Errorf("petite réponse compressée")
	}
}

// reponseTest : ResponseWriter de test qui compte les Flush.
type reponseTest struct {
	*httptest.ResponseRecorder
	flushs int
}

func (r *reponseTest) Flush() { r.flushs++; r.ResponseRecorder.Flush() }

func TestCompressionCas(t *testing.T) {
	grand := strings.Repeat("<tr><td>ligne de tableau</td></tr>\n", 200) // ~7 Kio
	cas := []struct {
		nom, methode, ae, ct, enc string
		code                      int
		corps                     string
		flushAvant                bool
		compresse                 bool
	}{
		{nom: "page", ae: "gzip", ct: "text/html; charset=utf-8", corps: grand, compresse: true},
		{nom: "json", ae: "gzip", ct: "application/json", corps: grand, compresse: true},
		{nom: "sans gzip", ae: "br", ct: "text/html", corps: grand},
		{nom: "petite", ae: "gzip", ct: "text/html", corps: "<p>court</p>"},
		{nom: "flux", ae: "gzip", ct: "text/event-stream", corps: grand},
		{nom: "flush avant 1 Kio", ae: "gzip", ct: "text/plain", corps: grand, flushAvant: true},
		{nom: "binaire", ae: "gzip", ct: "application/octet-stream", corps: grand},
		{nom: "déjà compressé", ae: "gzip", ct: "text/html", enc: "br", corps: grand},
		{nom: "partiel", ae: "gzip", ct: "text/plain", code: http.StatusPartialContent, corps: grand},
		{nom: "HEAD", methode: http.MethodHead, ae: "gzip", ct: "text/html", corps: ""},
		{nom: "sans type", ae: "gzip", corps: "<!doctype html><html>" + grand, compresse: true},
	}
	for _, c := range cas {
		t.Run(c.nom, func(t *testing.T) {
			m := c.methode
			if m == "" {
				m = http.MethodGet
			}
			r := httptest.NewRequest(m, "/", nil)
			r.Header.Set("Accept-Encoding", c.ae)
			w := &reponseTest{ResponseRecorder: httptest.NewRecorder()}
			g := avecCompression(w, r)
			if c.ct != "" {
				g.Header().Set("Content-Type", c.ct)
			}
			if c.enc != "" {
				g.Header().Set("Content-Encoding", c.enc)
			}
			g.Header().Set("Content-Length", strconv.Itoa(len(c.corps)))
			if c.code != 0 {
				g.WriteHeader(c.code)
			}
			if c.flushAvant {
				_, _ = g.Write([]byte(c.corps[:10]))
				g.Flush()
				_, _ = g.Write([]byte(c.corps[10:]))
			} else {
				_, _ = g.Write([]byte(c.corps))
			}
			g.fin()
			res := w.Result()
			corps, _ := io.ReadAll(res.Body)
			compresse := res.Header.Get("Content-Encoding") == "gzip"
			if compresse != c.compresse {
				t.Fatalf("compressé : %v, attendu %v", compresse, c.compresse)
			}
			if compresse {
				if res.Header.Get("Content-Length") != "" {
					t.Error("Content-Length gardé sur une réponse compressée")
				}
				zr, err := gzip.NewReader(bytes.NewReader(corps))
				if err != nil {
					t.Fatal(err)
				}
				corps, _ = io.ReadAll(zr)
			}
			if m == http.MethodGet && string(corps) != c.corps {
				t.Errorf("corps changé (%d octets au lieu de %d)", len(corps), len(c.corps))
			}
			if c.flushAvant && w.flushs == 0 {
				t.Error("Flush non transmis")
			}
		})
	}
}

// pageTest : page HTML d'environ 250 Kio, faite comme la page Logs
// (lignes de tableau proches les unes des autres).
func pageTest() []byte {
	var b bytes.Buffer
	b.WriteString("<!doctype html><html><head><title>Logs</title></head><body><table>")
	for i := 0; b.Len() < 250<<10; i++ {
		fmt.Fprintf(&b, `<tr data-logs-ouvrir="%d"><td class="doux sans-coupure">%02d:%02d</td><td><a href="/machines/vm-%d">vm-%d</a></td>`+
			`<td><span class="pastille attention">warning</span></td><td>upstream lent : %d.%d s pour /nextcloud/index.php?id=%d</td></tr>`+"\n",
			i, i%24, i%60, i%7, i%7, i%5, i%10, i*37)
	}
	b.WriteString("</table></body></html>")
	return b.Bytes()
}

// BenchmarkCompressionPage : coût d'une page de 250 Kio compressée au
// niveau 5 (compresseur réutilisé), et taille obtenue.
func BenchmarkCompressionPage(bm *testing.B) {
	page := pageTest()
	r := httptest.NewRequest(http.MethodGet, "/logs", nil)
	r.Header.Set("Accept-Encoding", "gzip")
	var taille int
	bm.SetBytes(int64(len(page)))
	bm.ReportAllocs()
	for bm.Loop() {
		w := httptest.NewRecorder()
		g := avecCompression(w, r)
		g.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = g.Write(page)
		g.fin()
		taille = w.Body.Len()
	}
	bm.ReportMetric(float64(taille), "octets_compresses")
	bm.ReportMetric(float64(len(page)), "octets_page")
}

// BenchmarkCompressionNiveaux : même page, niveaux 1, 5, 6 et 9 (choix du niveau).
func BenchmarkCompressionNiveaux(bm *testing.B) {
	page := pageTest()
	for _, n := range []int{1, 5, 6, 9} {
		bm.Run("niveau"+strconv.Itoa(n), func(bm *testing.B) {
			zw, _ := gzip.NewWriterLevel(io.Discard, n)
			var sortie bytes.Buffer
			bm.SetBytes(int64(len(page)))
			for bm.Loop() {
				sortie.Reset()
				zw.Reset(&sortie)
				_, _ = zw.Write(page)
				_ = zw.Close()
			}
			bm.ReportMetric(float64(sortie.Len()), "octets_compresses")
		})
	}
}

// --- A4 : scripts seulement là où ils servent ----------------------------------------

func TestScriptsFacultatifs(t *testing.T) {
	var w bytes.Buffer
	ecrireAvecScripts(&w, []byte("<head>"+marqueScripts+"</head><body><p>rien</p></body>"))
	if w.String() != "<head></head><body><p>rien</p></body>" {
		t.Errorf("sans courbe : %q", w.String())
	}
	w.Reset()
	ecrireAvecScripts(&w, []byte("<head>"+marqueScripts+`</head><body><div data-courbe="/data/x"></div><button data-passkey="creer"></button></body>`))
	for _, s := range []string{"uPlot.iife.min.js", "uPlot.min.css", "graphes.js", "passkey.js"} {
		if !strings.Contains(w.String(), s) {
			t.Errorf("%s absent", s)
		}
	}
	if strings.Contains(w.String(), marqueScripts) {
		t.Error("repère resté dans la page")
	}

	b := nouveauBanc(t)
	b.metriquesSimulees(t, []serieTest{
		{[]string{"__name__", "node_cpu_seconds_total", "instance", "web1", "cpu", "0", "mode", "idle"}, func(k int) float64 { return float64(k) * 25 }},
		{[]string{"__name__", "node_load5", "instance", "web1"}, constante(0.5)},
	})
	b.machinesApprouvees(t, "web1")
	if _, err := b.db.Exec(`UPDATE machines SET version_agent = '0.6.2' WHERE nom = 'web1'`); err != nil {
		t.Fatal(err)
	}
	ri := ReglagesInterface{} // Explorer : désactivé par défaut
	if r := b.c.interfaceCourante.Load(); r != nil {
		ri = *r
	}
	ri.Explorer = true
	b.c.interfaceCourante.Store(&ri)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	for _, c := range []struct {
		chemin           string
		courbes, passkey bool
	}{
		{"/", false, false}, {"/alerts", false, false}, {"/rules", false, false}, {"/logs", false, false},
		// Mon compte : passkey.js seulement pendant la création d'une
		// passkey (bouton data-passkey) ; ici, pas de HTTPS par nom : aucun.
		{"/account", false, false}, {"/machines/web1", true, false}, {"/explorer?expr=node_load5", true, false},
	} {
		code, corps, _ := b.get(cl, c.chemin)
		if code != http.StatusOK {
			t.Errorf("%s : %d", c.chemin, code)
			continue
		}
		if a := strings.Contains(corps, "data-courbe"); a != c.courbes {
			t.Errorf("%s : courbes %v, attendu %v (données du test)", c.chemin, a, c.courbes)
		}
		if a := strings.Contains(corps, "graphes.js") && strings.Contains(corps, "uPlot.iife.min.js") && strings.Contains(corps, "uPlot.min.css"); a != c.courbes {
			t.Errorf("%s : uPlot et graphes.js chargés %v, attendu %v", c.chemin, a, c.courbes)
		}
		if a := strings.Contains(corps, "passkey.js"); a != c.passkey {
			t.Errorf("%s : passkey.js %v, attendu %v", c.chemin, a, c.passkey)
		}
		if !strings.Contains(corps, "mirador.js") || !strings.Contains(corps, "push.js") || strings.Contains(corps, marqueScripts) {
			t.Errorf("%s : mirador.js / push.js absents ou repère resté", c.chemin)
		}
	}
}
