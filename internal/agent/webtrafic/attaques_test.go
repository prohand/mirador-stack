// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"mirador-stack/internal/protocole"
)

func TestGenreAttaque(t *testing.T) {
	for chemin, veut := range map[string]string{
		"/": "", "/index.php?page=2&tri=nom": "", "/recherche?q=union+europ%C3%A9enne": "", "/blog/select-from-the-best": "",
		"/api/items?filter=a%27or%27b": "", "/.well-known/acme-challenge/x": "", "/images/logo.png?v=1.2": "", "/c++/faq": "", "/search?q=script": "",
		"/depot/projet.git/info/refs?service=git-upload-pack": "", "/environnement": "", "/a..b": "", "/%zz": "",
		"/?id=1%20UNION%20SELECT%201,2": "sql", "/?id=1+union+all+select+null": "sql", "/?id=1%27%20or%201=1--": "sql", "/?a=sleep(5)": "sql",
		"/?q=%3Cscript%3Ealert(1)%3C/script%3E": "xss", "/?q=%253Cscript%253E": "xss",
		"/cgi-bin/.%2e/.%2e/.%2e/bin/sh": "commande", "/?x=${jndi:ldap://a/b}": "commande",
		"/vendor/phpunit/phpunit/src/Util/PHP/eval-stdin.php": "commande",
		"/../../etc/passwd": "remontée", "/?f=..%2f..%2f..%2fetc%2fpasswd": "remontée",
		"/.env": "fichier", "/app/.env.local": "fichier", "/.git/config": "fichier", "/wp-config.php~": "fichier",
		"/wp-login.php": "connexion", "/phpMyAdmin/index.php": "connexion",
	} {
		if g := genreAttaque(chemin); g != veut {
			t.Errorf("%s : %q, attendu %q", chemin, g, veut)
		}
	}
}

func TestAttaquesNotees(t *testing.T) {
	l := &Lecteur{}
	an := Analyseur{Serveur: "nginx"}
	noter := func(ip, requete string, code, taille string) {
		t.Helper()
		r, ok := an.Analyser(ip + ` - - [20/Dec/2026:12:00:00 +0000] "` + requete + ` HTTP/1.1" ` + code + ` ` + taille + ` "-" "curl/8" "site.example"`)
		if !ok {
			t.Fatalf("illisible : %s", requete)
		}
		l.att.noter(&r, &l.opt)
	}
	noter("203.0.113.7", "GET /", "200", "1000")
	noter("203.0.113.7", "GET /?id=1 or 1=1&motdepasse=SECRET", "404", "10")
	noter("203.0.113.7", "GET /?id=2 or 1=1", "404", "10")
	noter("203.0.113.7", "GET /.env", "200", "321")
	noter("203.0.113.7", "GET /.git/config", "404", "10")
	noter("203.0.113.7", "GET /wp-login.php", "200", "4000") // vrai WordPress
	noter("203.0.113.7", "POST /wp-login.php", "302", "0")   // connexion réussie
	noter("203.0.113.7", "POST /wp-login.php", "200", "4100")
	e := l.Attaques()
	if err := e.Valider(); err != nil {
		t.Fatal(err)
	}
	vus := map[string]protocole.AttaqueWeb{}
	for _, a := range e.Lignes {
		vus[a.Genre+a.Chemin] = a
		if strings.Contains(a.Chemin, "SECRET") || strings.Contains(a.Chemin, "?") {
			t.Errorf("paramètres envoyés : %+v", a)
		}
	}
	if len(e.Lignes) != 4 || vus["sql/"].N != 2 || !vus["fichier/.env"].Servi || vus["fichier/.git/config"].Servi || vus["connexion/wp-login.php"].N != 1 || vus["sql/"].Client != "203.0.113.7" {
		t.Errorf("lignes : %+v", e.Lignes)
	}
	if len(l.Attaques().Lignes) != 0 {
		t.Error("envoyées deux fois")
	}
	// Site qui répond la même page à tout, ou sa page d'accueil.
	for _, taille := range []string{"1000", "777"} {
		noter("203.0.113.7", "GET /.env", "200", taille)
		if taille == "777" {
			noter("203.0.113.7", "GET /.git/config", "200", taille)
		}
		if e := l.Attaques(); slices.ContainsFunc(e.Lignes, func(a protocole.AttaqueWeb) bool { return a.Servi }) {
			t.Errorf("page unique prise pour un fichier : %+v", e.Lignes)
		}
	}
	// Balayage de milliers de chemins : borné, rien d'oublié dans le compte.
	for i := range 1000 {
		noter("203.0.113.7", "GET /"+strings.Repeat("a", 1+i%150)+"x/"+strings.Repeat("b", i/150)+"/.env", "404", "1")
	}
	n, tours := 0, 0
	for e := l.Attaques(); len(e.Lignes) > 0; e = l.Attaques() {
		if err := e.Valider(); err != nil {
			t.Fatal(err)
		}
		tours++
		for _, a := range e.Lignes {
			n += a.N
		}
	}
	if n != 1000 || tours > 2 {
		t.Errorf("%d requêtes en %d envois", n, tours)
	}
}

// Fausse alerte du 27/12 (SPEC § 444) : page de connexion rendue avec un
// « 200 » pour n'importe quelle adresse.
func TestPageDeConnexionPasUnFichier(t *testing.T) {
	l := &Lecteur{}
	an := Analyseur{Serveur: "traefik"}
	servis := func() (s []string) {
		for _, a := range l.Attaques().Lignes {
			if a.Servi {
				s = append(s, a.Site+a.Chemin)
			}
		}
		return s
	}
	noter := func(hote, routeur, chemin string, taille int) {
		t.Helper()
		r, ok := an.Analyser(fmt.Sprintf(`{"ClientHost":"203.0.113.7","RequestMethod":"GET","RequestHost":"%s","RequestPath":"%s","DownstreamStatus":200,"DownstreamContentSize":%d,"Duration":1000000,"RouterName":"%s","request_User-Agent":"x"}`, hote, chemin, taille, routeur))
		if !ok {
			t.Fatal("ligne illisible")
		}
		l.att.noter(&r, &l.opt)
	}
	// Pangolin : jamais, même au premier fichier demandé.
	noter("pangolin.example", "next-router@file", "/.env.production", 9120)
	if s := servis(); len(s) != 0 {
		t.Errorf("Pangolin : %v", s)
	}
	// Autre site du même genre, une demande par envoi : le premier fichier
	// seul peut tromper, plus les suivants, malgré quelques octets d'écart.
	noter("appli.example", "appli@docker", "/", 9000)
	for _, x := range []struct {
		chemin string
		taille int
	}{{"/.env", 9040}, {"/.env.production", 9133}, {"/.git/config", 8990}, {"/.env", 9041}} {
		noter("appli.example", "appli@docker", x.chemin, x.taille)
		if s := servis(); len(s) != 0 {
			t.Errorf("page de connexion : %v", s)
		}
	}
	// Vrais fichiers : petits, ou loin de la taille des pages.
	noter("appli.example", "appli@docker", "/.env.local", 412)
	noter("appli.example", "appli@docker", "/dump.sql", 880000)
	if s := servis(); len(s) != 2 {
		t.Errorf("vrais fichiers : %v", s)
	}
	noter("appli.example", "appli@docker", "/.env.local", 412) // redemandé plus tard : toujours signalé
	noter("petit.example", "petit@docker", "/", 400)
	noter("petit.example", "petit@docker", "/.env", 412)
	if s := servis(); len(s) != 2 {
		t.Errorf("petits fichiers : %v", s)
	}
	// Noms de sites inventés : mémoire bornée, un vrai fichier reste vu.
	for i := range 5000 {
		noter(fmt.Sprintf("x%d.example", i), "r@docker", "/", 100)
	}
	noter("neuf.example", "r@docker", "/.env", 300)
	if s := servis(); len(l.att.reponses) > maxSitesReponses || !slices.Contains(s, "neuf.example/.env") {
		t.Errorf("%d sites gardés, %v", len(l.att.reponses), s)
	}
}

func BenchmarkGenreAttaque(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		genreAttaque("/boutique/produits/chaussures?page=2&tri=prix&couleur=bleu%20marine")
	}
}
