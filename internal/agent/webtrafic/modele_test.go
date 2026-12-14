// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"strings"
	"testing"
)

// Formats personnalisés (SPEC § 219, lot 4).
func TestModeleNginx(t *testing.T) {
	m, err := CompilerModele(`'$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent" rt=$request_time uct="$upstream_connect_time" urt="$upstream_response_time" vhost=$host'`)
	if err != nil {
		t.Fatal(err)
	}
	r, ok := m.Lire(`203.0.113.7 - - [13/Dec/2026:12:41:07 +0100] "GET /api/x?jeton=1 HTTP/1.1" 502 157 "-" "Mozilla/5.0 (X11; Linux) Firefox/120.0" rt=1.204 uct="0.001" urt="1.203, 0.002" vhost=Cloud.Exemple.fr`)
	if !ok || r.IP != "203.0.113.7" || r.Methode != "GET" || r.Chemin != "/api/x" || r.Code != 502 || r.Envoye != 157 ||
		r.Duree != 1.204 || r.Hote != "cloud.exemple.fr" || !strings.Contains(r.Logiciel, "Firefox") {
		t.Fatalf("%+v %v", r, ok)
	}
	// Sans $request_time : durée de l'amont (la première).
	m, _ = CompilerModele(`$remote_addr [$time_local] "$request" $status $upstream_response_time`)
	if r, ok := m.Lire(`192.0.2.1 [13/Dec/2026:12:41:07 +0100] "POST / HTTP/2.0" 200 0.050, 0.010`); !ok || r.Duree != 0.05 || r.Code != 200 {
		t.Fatalf("amont : %+v %v", r, ok)
	}
	// Ligne d'un autre format : refusée.
	if _, ok := m.Lire(`autre chose`); ok {
		t.Error("ligne étrangère acceptée")
	}
	if _, ok := m.Lire(`192.0.2.1 [x] "GET / HTTP/1.1" abc 1`); ok {
		t.Error("code invalide accepté")
	}
}

func TestModeleApache(t *testing.T) {
	m, err := CompilerModele(`"%v:%p %h %l %u %t \"%r\" %>s %O \"%{Referer}i\" \"%{User-Agent}i\" %D"`)
	if err != nil {
		t.Fatal(err)
	}
	r, ok := m.Lire(`www.exemple.fr:443 198.51.100.4 - - [13/Dec/2026:12:41:07 +0100] "GET /index.php HTTP/1.1" 200 5120 "-" "curl/8.0" 23456`)
	if !ok || r.Hote != "www.exemple.fr" || r.IP != "198.51.100.4" || r.Code != 200 || r.Envoye != 5120 || r.Duree != 0.023456 || r.Logiciel != "curl/8.0" {
		t.Fatalf("%+v %v", r, ok)
	}
	m, err = CompilerModele(`%a %{ms}T %>s %%`)
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := m.Lire(`192.0.2.9 12 404 %`); !ok || r.Duree != 0.012 || r.Code != 404 {
		t.Fatalf("%%{ms}T : %+v %v", r, ok)
	}
}

func TestModeleRefus(t *testing.T) {
	for _, s := range []string{
		"", "   ", strings.Repeat("$status ", 200), "$status\n$remote_addr", "$remote_addr $request",
		"$remote_addr$status",          // deux champs collés
		"%h%>s",                        // idem
		"${status",                     // accolade ouverte
		"%{User-Agent",                 // idem
		"%h %",                         // % seul à la fin
		strings.Repeat("$status ", 41), // trop de champs
	} {
		if _, err := CompilerModele(s); err == nil {
			t.Errorf("%q accepté", s)
		}
	}
}

// Le modèle passe avant la reconnaissance automatique ; une ligne qu'il ne
// lit pas est essayée avec les autres formats.
func TestAnalyseurModele(t *testing.T) {
	m, _ := CompilerModele(`$host|$remote_addr|$status|$request_time|$request`)
	a := Analyseur{Serveur: "nginx", Modele: m}
	r, ok := a.Analyser(`cloud.exemple.fr|192.0.2.1|200|0.004|GET /x HTTP/1.1`)
	if !ok || a.Format != FormatPerso || r.Hote != "cloud.exemple.fr" || r.Chemin != "/x" {
		t.Fatalf("modèle : %+v %v %s", r, ok, a.Format)
	}
	if _, ok := a.Analyser(`203.0.113.24 - - [13/Dec/2026:12:41:07 +0100] "GET /x HTTP/1.1" 200 1000 "-" "Mozilla/5.0"`); !ok || a.Format != FormatCombined {
		t.Fatalf("repli sur combined : %v %s", ok, a.Format)
	}
	if _, ok := a.Analyser(`cloud.exemple.fr|192.0.2.1|301|0.004|GET / HTTP/1.1`); !ok || a.Format != FormatPerso {
		t.Fatalf("retour au modèle : %s", a.Format)
	}
}

// Ligne hostile : longue, pleine de séparateurs ; une seule passe.
func BenchmarkModele(b *testing.B) {
	m, _ := CompilerModele(`$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent" $request_time $host`)
	ligne := `203.0.113.7 - - [13/Dec/2026:12:41:07 +0100] "GET /api/users/42 HTTP/1.1" 200 157 "-" "Mozilla/5.0 (X11; Linux x86_64; rv:120.0) Gecko/20100101 Firefox/120.0" 0.012 cloud.exemple.fr`
	b.ReportAllocs()
	for b.Loop() {
		if _, ok := m.Lire(ligne); !ok {
			b.Fatal("non lu")
		}
	}
}
