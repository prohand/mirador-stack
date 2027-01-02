// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"math"
	"testing"

	"mirador-stack/internal/protocole"
)

// Lignes d'exemple (valeurs fictives : adresses de documentation, noms
// exemple.fr), une par format et par serveur.
func TestFormats(t *testing.T) {
	cas := []struct {
		nom, serveur, ligne, format string
		attendu                     Requete
	}{
		{"nginx combined", "nginx",
			`203.0.113.24 - - [13/Dec/2026:12:41:07 +0100] "GET /api/v1/photos?jeton=secret HTTP/1.1" 200 48213 "https://photos.exemple.fr/" "Mozilla/5.0 (X11; Linux x86_64)"`,
			FormatCombined, Requete{Methode: "GET", Chemin: "/api/v1/photos", Code: 200, Envoye: 48213, Recu: -1, Duree: -1, IP: "203.0.113.24", Logiciel: "Mozilla/5.0 (X11; Linux x86_64)"}},
		{"nginx combined + durée + hôte", "nginx",
			`198.51.100.7 - - [13/Dec/2026:12:41:07 +0100] "POST /login HTTP/2.0" 302 0 "-" "curl/8.5.0" 0.042 0.040 cloud.exemple.fr`,
			FormatCombined, Requete{Hote: "cloud.exemple.fr", Methode: "POST", Chemin: "/login", Code: 302, Envoye: 0, Recu: -1, Duree: 0.042, IP: "198.51.100.7", Logiciel: "curl/8.5.0"}},
		{"nginx common", "nginx",
			`192.0.2.150 - - [13/Dec/2026:12:41:06 +0100] "GET /wp-login.php HTTP/1.1" 404 153`,
			FormatCommon, Requete{Methode: "GET", Chemin: "/wp-login.php", Code: 404, Envoye: 153, Recu: -1, Duree: -1, IP: "192.0.2.150", Attaque: "connexion"}},
		{"requête mal formée (TLS en clair)", "nginx",
			`192.0.2.9 - - [13/Dec/2026:12:41:06 +0100] "\x16\x03\x01\x02\x00\x01\x00\x01\xFC\x03\x03" 400 157 "-" "-"`,
			FormatCombined, Requete{Code: 400, Envoye: 157, Recu: -1, Duree: -1, IP: "192.0.2.9", Logiciel: "-"}},
		{"Apache vhost_combined + %D", "apache",
			`wiki.exemple.fr:443 203.0.113.9 - - [13/Dec/2026:12:41:06 +0100] "GET /index.php HTTP/1.1" 200 5120 "-" "Mozilla/5.0" 210500`,
			FormatVhostCombined, Requete{Hote: "wiki.exemple.fr", Methode: "GET", Chemin: "/index.php", Code: 200, Envoye: 5120, Recu: -1, Duree: 0.2105, IP: "203.0.113.9", Logiciel: "Mozilla/5.0"}},
		{"Traefik CLF", "traefik",
			`203.0.113.24 - - [13/Dec/2026:11:41:07 +0000] "PROPFIND /remote.php/dav/files/x HTTP/2.0" 207 2048 "-" "Nextcloud" 1532 "cloud@docker" "http://172.18.0.5:80" 41ms`,
			FormatTraefikCLF, Requete{Routeur: "cloud", Methode: "PROPFIND", Chemin: "/remote.php/dav/files/x", Code: 207, Envoye: 2048, Recu: -1, Duree: 0.041, IP: "203.0.113.24", Logiciel: "Nextcloud"}},
		{"Traefik JSON", "traefik",
			`{"ClientHost":"203.0.113.24","DownstreamContentSize":2048,"DownstreamStatus":207,"Duration":41234567,"RequestContentSize":120,"RequestHost":"cloud.exemple.fr","RequestMethod":"PROPFIND","RequestPath":"/remote.php/dav?x=1","RouterName":"cloud@docker","request_User-Agent":"Nextcloud","level":"info","msg":"","time":"2026-12-13T11:41:07Z"}`,
			FormatJSON, Requete{Hote: "cloud.exemple.fr", Routeur: "cloud", Methode: "PROPFIND", Chemin: "/remote.php/dav", Code: 207, Envoye: 2048, Recu: 120, Duree: 0.041234567, IP: "203.0.113.24", Logiciel: "Nextcloud"}},
		{"Caddy JSON", "caddy",
			`{"level":"info","ts":1765626067.1,"logger":"http.log.access.log0","msg":"handled request","request":{"remote_ip":"198.51.100.40","client_ip":"198.51.100.40","proto":"HTTP/2.0","method":"GET","host":"api.exemple.fr","uri":"/v2/items?page=2","headers":{"User-Agent":["python-requests/2.31"]}},"bytes_read":0,"user_id":"","duration":1.2034,"size":312,"status":502,"resp_headers":{}}`,
			FormatJSON, Requete{Hote: "api.exemple.fr", Methode: "GET", Chemin: "/v2/items", Code: 502, Envoye: 312, Recu: 0, Duree: 1.2034, IP: "198.51.100.40", Logiciel: "python-requests/2.31"}},
		{"nginx JSON (escape=json)", "nginx",
			`{"time":"2026-12-13T12:41:07+01:00","remote_addr":"203.0.113.9","host":"photos.exemple.fr","request":"GET /api/v1/photos?x HTTP/1.1","status":"200","body_bytes_sent":"48213","request_time":"0.077","http_user_agent":"Mozilla/5.0"}`,
			FormatJSON, Requete{Hote: "photos.exemple.fr", Methode: "GET", Chemin: "/api/v1/photos", Code: 200, Envoye: 48213, Recu: -1, Duree: 0.077, IP: "203.0.113.9", Logiciel: "Mozilla/5.0"}},
		{"Nginx Proxy Manager", "npm",
			`[13/Dec/2026:12:41:07 +0100] - 200 200 - GET https domotique.exemple.fr "/api/states?token=x" [Client 203.0.113.70] [Length 1532] [Gzip 3.12] [Sent-to 192.168.35.30] "Mozilla/5.0" "-"`,
			FormatNPM, Requete{Hote: "domotique.exemple.fr", Methode: "GET", Chemin: "/api/states", Code: 200, Envoye: 1532, Recu: -1, Duree: -1, IP: "203.0.113.70", Logiciel: "Mozilla/5.0", Origine: protocole.OrigineApp}},
		{"HAProxy httplog (rsyslog)", "haproxy",
			`Dec 13 12:41:07 lb1 haproxy[1234]: 203.0.113.24:51234 [13/Dec/2026:12:41:07.123] https~ web/web1 0/0/1/40/41 200 2048 - - ---- 3/3/1/1/0 0/0 {cloud.exemple.fr|Mozilla} "GET /index.html HTTP/1.1"`,
			FormatHAProxyHTTP, Requete{Hote: "cloud.exemple.fr", Routeur: "https~", Methode: "GET", Chemin: "/index.html", Code: 200, Envoye: 2048, Recu: -1, Duree: 0.041, IP: "203.0.113.24", Origine: protocole.OrigineApp, DureeApp: 0.04}},
		{"HAProxy tcplog (journal)", "haproxy",
			`198.51.100.7:40000 [13/Dec/2026:12:41:07.123] tcp-443 tls/srv1 0/1/5230 9120 -- 2/2/1/1/0 0/0`,
			FormatHAProxyTCP, Requete{Routeur: "tcp-443", Envoye: 9120, Recu: -1, Duree: 5.23, IP: "198.51.100.7", TCP: true}},
	}
	for _, c := range cas {
		a := &Analyseur{Serveur: c.serveur}
		r, ok := a.Analyser(c.ligne)
		if !ok {
			t.Errorf("%s : ligne non reconnue", c.nom)
			continue
		}
		if a.Format != c.format {
			t.Errorf("%s : format %q, attendu %q", c.nom, a.Format, c.format)
		}
		if math.Abs(r.Duree-c.attendu.Duree) < 1e-9 {
			r.Duree = c.attendu.Duree
		}
		if r != c.attendu {
			t.Errorf("%s :\n lu      %+v\n attendu %+v", c.nom, r, c.attendu)
		}
	}
}

// Lignes qui ne sont pas des accès : refusées (journal du programme,
// erreurs, bruit).
func TestPasDesAcces(t *testing.T) {
	for _, l := range []string{
		``,
		`time="2026-12-13T11:41:07Z" level=info msg="Configuration loaded from flags."`,
		`{"level":"info","ts":1765626067.1,"logger":"tls","msg":"certificate obtained"}`,
		`2026/12/13 12:41:07 [error] 1234#1234: *5 open() "/usr/share/nginx/html/x" failed (2: No such file or directory)`,
		`{"level":"info"`,
		`AH00558: apache2: Could not reliably determine the server's fully qualified domain name`,
		`Proxy web started.`,
	} {
		a := &Analyseur{Serveur: "nginx"}
		if r, ok := a.Analyser(l); ok {
			t.Errorf("%q reconnue à tort : %+v (%s)", l, r, a.Format)
		}
	}
}

// Une source qui change de format (configuration modifiée) : le nouveau
// format est retenu.
func TestChangementDeFormat(t *testing.T) {
	a := &Analyseur{Serveur: "nginx"}
	if _, ok := a.Analyser(`192.0.2.150 - - [13/Dec/2026:12:41:06 +0100] "GET / HTTP/1.1" 200 15`); !ok || a.Format != FormatCommon {
		t.Fatalf("common : %q", a.Format)
	}
	if _, ok := a.Analyser(`{"remote_addr":"192.0.2.1","status":200,"request_time":0.01}`); !ok || a.Format != FormatJSON {
		t.Fatalf("passage en JSON : %q", a.Format)
	}
}

func TestNormaliserHote(t *testing.T) {
	for entree, attendu := range map[string]string{
		"Cloud.Exemple.FR:443": "cloud.exemple.fr", "exemple.fr.": "exemple.fr", "203.0.113.5": "", "[2001:db8::1]:443": "",
		"-": "", "a b": "", "<script>": "", "x_y.exemple.fr": "x_y.exemple.fr",
	} {
		if r := normaliserHote(entree); r != attendu {
			t.Errorf("%q → %q, attendu %q", entree, r, attendu)
		}
	}
}

// Ligne vide, avec la fin de ligne de Windows : illisible, pas une panne
// (SPEC § 625). Un proxy qui écrivait « \r\n » arrêtait la lecture des journaux.
func TestAnalyserLigneVide(t *testing.T) {
	m, err := CompilerModele("$remote_addr $status")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range []string{"", "\n", "\r\n", "\r", "\r\r\n\n", " ", " \r\n"} {
		for _, a := range []*Analyseur{{}, {Format: FormatJSON}, {Format: FormatHAProxyHTTP}, {Format: FormatCombined}, {Modele: m}} {
			if r, ok := a.Analyser(l); ok {
				t.Errorf("%q lue comme une requête : %+v", l, r)
			}
		}
	}
}
