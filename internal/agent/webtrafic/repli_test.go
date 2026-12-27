// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"mirador-stack/internal/agent/metrics"
)

// Pages d'exemple (extraits de la forme réelle, valeurs inventées).
const pageTraefik = `# HELP traefik_entrypoint_requests_total How many HTTP requests processed on an entrypoint.
# TYPE traefik_entrypoint_requests_total counter
traefik_entrypoint_requests_total{code="200",entrypoint="websecure",method="GET",protocol="http"} 900
traefik_router_requests_total{code="200",method="GET",protocol="http",router="cloud@docker",service="cloud@docker"} 600
traefik_router_requests_total{code="502",method="GET",protocol="http",router="cloud@docker",service="cloud@docker"} 6
traefik_router_requests_total{code="404",method="GET",protocol="http",router="wiki@file",service="wiki@file"} 30
traefik_router_request_duration_seconds_bucket{code="200",method="GET",protocol="http",router="cloud@docker",service="cloud@docker",le="0.1"} 500
traefik_router_request_duration_seconds_bucket{code="200",method="GET",protocol="http",router="cloud@docker",service="cloud@docker",le="0.3"} 580
traefik_router_request_duration_seconds_bucket{code="200",method="GET",protocol="http",router="cloud@docker",service="cloud@docker",le="1.2"} 600
traefik_router_request_duration_seconds_bucket{code="200",method="GET",protocol="http",router="cloud@docker",service="cloud@docker",le="5"} 600
traefik_router_request_duration_seconds_bucket{code="200",method="GET",protocol="http",router="cloud@docker",service="cloud@docker",le="+Inf"} 600
traefik_router_request_duration_seconds_sum{code="200",method="GET",protocol="http",router="cloud@docker",service="cloud@docker"} 42.5
traefik_router_request_duration_seconds_count{code="200",method="GET",protocol="http",router="cloud@docker",service="cloud@docker"} 600
traefik_router_responses_bytes_total{code="200",method="GET",protocol="http",router="cloud@docker",service="cloud@docker"} 123456
traefik_router_requests_bytes_total{code="200",method="GET",protocol="http",router="cloud@docker",service="cloud@docker"} 789
`

const pageCaddy = `caddy_http_request_duration_seconds_bucket{code="200",handler="subroute",host="Photos.Exemple.fr",method="GET",server="srv0",le="0.05"} 90
caddy_http_request_duration_seconds_bucket{code="200",handler="subroute",host="Photos.Exemple.fr",method="GET",server="srv0",le="+Inf"} 100
caddy_http_request_duration_seconds_sum{code="200",handler="subroute",host="Photos.Exemple.fr",method="GET",server="srv0"} 3
caddy_http_request_duration_seconds_count{code="200",handler="subroute",host="Photos.Exemple.fr",method="GET",server="srv0"} 100
caddy_http_request_duration_seconds_count{code="200",handler="reverse_proxy",host="Photos.Exemple.fr",method="GET",server="srv0"} 80
caddy_http_request_duration_seconds_count{code="503",handler="subroute",host="Photos.Exemple.fr",method="GET",server="srv0"} 4
caddy_http_response_size_bytes_sum{code="200",handler="subroute",host="Photos.Exemple.fr",method="GET",server="srv0"} 5000
caddy_http_requests_in_flight{handler="subroute",server="srv0"} 1
go_goroutines 42
`

const pageStub = "Active connections: 2 \nserver accepts handled requests\n 16630948 16630948 31070465 \nReading: 0 Writing: 1 Waiting: 1 \n"

func lirePageTexte(t *testing.T, page, serveur string) (string, []siteRepli) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(page)) }))
	defer srv.Close()
	u, _ := url.Parse(srv.URL + "/metrics")
	return lirePage(context.Background(), clientRepli(), u, serveur, nil)
}

func TestRepliTraefik(t *testing.T) {
	etat, sites := lirePageTexte(t, pageTraefik, "traefik")
	if etat != RepliLu || len(sites) != 2 || sites[0].site != "cloud" || sites[1].site != "wiki" {
		t.Fatalf("%s %+v", etat, sites)
	}
	c := sites[0]
	if c.requetes[0] != 600 || c.requetes[3] != 6 || c.envoye != 123456 || c.recu != 789 || c.nb != 600 {
		t.Fatalf("cloud : %+v", c)
	}
	// Nos seaux : 0,01 → 500×0,1 = 50 ; 0,1 → 500 ; 0,25 → 500+80×0,75 = 560 ;
	// 1 → 580+20×(0,7/0,9) ; 2,5 → 600 ; +Inf → 600.
	if c.cumul[0] != 50 || c.cumul[3] != 500 || c.cumul[4] != 560 || c.cumul[7] != 600 || c.cumul[8] != 600 || c.bornes != 9 {
		t.Fatalf("seaux : %v", c.cumul)
	}
	for i := 1; i < len(c.cumul); i++ {
		if c.cumul[i] < c.cumul[i-1] {
			t.Fatalf("seaux décroissants : %v", c.cumul)
		}
	}
	if sites[1].requetes[2] != 30 || sites[1].avecDuree {
		t.Fatalf("wiki : %+v", sites[1])
	}
	// Sans routeurs (addRoutersLabels absent) : point d'entrée, site « - ».
	sansRouteurs := strings.Join(slicesFiltre(strings.Split(pageTraefik, "\n"), "traefik_router"), "\n")
	if _, s := lirePageTexte(t, sansRouteurs, "traefik"); len(s) != 1 || s[0].site != SiteSansNom || s[0].requetes[0] != 900 {
		t.Fatalf("point d'entrée : %+v", s)
	}
}

func slicesFiltre(lignes []string, sauf string) []string {
	var out []string
	for _, l := range lignes {
		if !strings.HasPrefix(l, sauf) {
			out = append(out, l)
		}
	}
	return out
}

func TestRepliCaddy(t *testing.T) {
	etat, sites := lirePageTexte(t, pageCaddy, "caddy")
	// Handler « subroute » gardé (le plus de requêtes), hôte en minuscules.
	if etat != RepliLu || len(sites) != 1 || sites[0].site != "photos.exemple.fr" {
		t.Fatalf("%s %+v", etat, sites)
	}
	s := sites[0]
	if s.requetes[0] != 100 || s.requetes[3] != 4 || s.envoye != 5000 || s.nb != 104 || s.cumul[2] != 90 {
		t.Fatalf("%+v", s)
	}
}

func TestRepliStubStatus(t *testing.T) {
	etat, sites := lirePageTexte(t, pageStub, "nginx")
	if etat != RepliLu || len(sites) != 1 || sites[0].requetes[4] != 31070465 {
		t.Fatalf("%s %+v", etat, sites)
	}
	if etat, _ := lirePageTexte(t, "<html>bienvenue</html>", "nginx"); etat != RepliIllisible {
		t.Errorf("page html : %s", etat)
	}
	if etat, _ := lirePageTexte(t, "go_goroutines 3\n", "traefik"); etat != RepliIllisible {
		t.Errorf("page sans traefik : %s", etat)
	}
}

func TestRepliRefus(t *testing.T) {
	// Redirection : pas suivie (code 302 = injoignable).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/metrics" {
			http.Redirect(w, r, "http://203.0.113.1/metrics", http.StatusFound)
			return
		}
		w.Write([]byte(strings.Repeat("traefik_x 1\n", tailleMaxRepli/12+10)))
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL + "/metrics")
	if etat, _ := lirePage(context.Background(), clientRepli(), u, "traefik", nil); etat != RepliInjoignable {
		t.Errorf("redirection : %s", etat)
	}
	u, _ = url.Parse(srv.URL + "/gros")
	if etat, _ := lirePage(context.Background(), clientRepli(), u, "traefik", nil); etat != RepliTropGrand {
		t.Errorf("page géante : %s", etat)
	}
	// Adresse publique : refusée à la connexion, sans rien envoyer.
	u, _ = url.Parse("http://203.0.113.1:9/metrics")
	if etat, _ := lirePage(context.Background(), clientRepli(), u, "traefik", nil); etat != RepliInjoignable {
		t.Errorf("adresse publique : %s", etat)
	}
	if err := controleRepli("tcp", "203.0.113.1:80", nil); err == nil {
		t.Error("adresse publique acceptée")
	}
	for _, a := range []string{"127.0.0.1:8080", "[::1]:80", "192.168.1.5:2019", "10.0.0.1:80"} {
		if err := controleRepli("tcp", a, nil); err != nil {
			t.Errorf("%s : %v", a, err)
		}
	}
}

// Lecteur entier : page lue, séries envoyées avec origine="metriques" ;
// dès qu'un journal nginx est lu, la page stub_status n'est plus demandée.
func TestRepliLecteur(t *testing.T) {
	appels := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		appels++
		w.Write([]byte(pageStub))
	}))
	defer srv.Close()
	l := Nouveau(Options{Racine: t.TempDir(), Repli: []Repli{{Serveur: "nginx", Adresse: srv.URL + "/stub"},
		{Serveur: "inconnu", Adresse: "http://127.0.0.1/"}}})
	if len(l.replis) != 1 {
		t.Fatalf("replis : %d", len(l.replis))
	}
	b := metrics.NewBatch(64, nil)
	l.Collecter(b)
	if !strings.Contains(texteLot(b), "mirador_web_repli_info{serveur=nginx,adresse="+srv.URL+"/stub,etat=attente,} 1") {
		t.Fatalf("avant lecture :\n%s", texteLot(b))
	}
	client := clientRepli()
	l.lireReplis(context.Background(), client)
	b = metrics.NewBatch(64, nil)
	l.Collecter(b)
	txt := texteLot(b)
	if !strings.Contains(txt, "mirador_web_requetes_total{site=-,serveur=nginx,classe=autre,origine=metriques,} 3.1070465e+07") ||
		strings.Contains(txt, "classe=2xx") || !strings.Contains(txt, "etat=lu") {
		t.Fatalf("après lecture :\n%s", txt)
	}
	// Un journal nginx lu : page ignorée.
	l.mu.Lock()
	s := l.sourceVerrou("fichier:/var/log/nginx/access.log", "nginx", genreFichier)
	l.mu.Unlock()
	l.traiter(s, ligneNginx(200, "a.exemple.fr", 0.01), true)
	l.lireReplis(context.Background(), client)
	b = metrics.NewBatch(64, nil)
	l.Collecter(b)
	txt = texteLot(b)
	if appels != 1 || !strings.Contains(txt, "etat=inutile") || strings.Contains(txt, "origine=metriques") {
		t.Fatalf("journal lu : %d appels\n%s", appels, txt)
	}
}

// Format personnalisé refusé : état « format » sur la source.
func TestLecteurFormatRefuse(t *testing.T) {
	l := Nouveau(Options{Racine: t.TempDir(), Formats: map[string]string{
		"fichier:/a.log": "$remote_addr $request", "fichier:/b.log": "$remote_addr|$status"}})
	l.mu.Lock()
	a := l.sourceVerrou("fichier:/a.log", "nginx", genreFichier)
	bb := l.sourceVerrou("fichier:/b.log", "nginx", genreFichier)
	l.mu.Unlock()
	l.traiter(bb, "192.0.2.1|204", true)
	if a.etat != "format" || bb.an.Format != FormatPerso || bb.reconnues != 1 {
		t.Fatalf("%q %q %d", a.etat, bb.an.Format, bb.reconnues)
	}
}

func BenchmarkRepliTraefik(b *testing.B) {
	// 100 routeurs × 3 codes : page d'un gros Traefik.
	var sb strings.Builder
	for r := range 100 {
		for _, code := range []string{"200", "404", "502"} {
			etq := `code="` + code + `",method="GET",protocol="http",router="r` + strconv.Itoa(r) + `@docker",service="s@docker"`
			sb.WriteString("traefik_router_requests_total{" + etq + "} 1234\n")
			for _, le := range []string{"0.1", "0.3", "1.2", "5", "+Inf"} {
				sb.WriteString("traefik_router_request_duration_seconds_bucket{" + etq + `,le="` + le + `"} 1000` + "\n")
			}
			sb.WriteString("traefik_router_request_duration_seconds_sum{" + etq + "} 12\n")
			sb.WriteString("traefik_router_request_duration_seconds_count{" + etq + "} 1234\n")
		}
	}
	page := sb.String()
	b.SetBytes(int64(len(page)))
	b.ReportAllocs()
	for b.Loop() {
		if s, err := lireMetriquesWeb(strings.NewReader(page), "traefik", nil); err != nil || len(s) != MaxSites+1 {
			b.Fatal(err, len(s))
		}
	}
}

func TestLigneProm(t *testing.T) {
	etiq := map[string]string{}
	tous := func(string) bool { return true }
	s, ok := lireLigneProm(`traefik_x{a="b\"c",d="e\\f",g="h"} 12.5 1700000000000`, tous, etiq)
	if !ok || s.valeur != 12.5 || etiq["a"] != `b"c` || etiq["d"] != `e\f` || etiq["g"] != "h" {
		t.Fatalf("%+v %v %v", s, etiq, ok)
	}
	for _, l := range []string{"# HELP x", "", "x{a=\"b\" 1", "x{a=b} 1", "x NaN", "x -1", "x abc", "{a=\"b\"} 1"} {
		if _, ok := lireLigneProm(l, tous, etiq); ok {
			t.Errorf("%q acceptée", l)
		}
	}
}
