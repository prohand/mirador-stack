// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"fmt"
	"math"
	"testing"

	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/protocole"
)

// Qui a répondu, et en combien de temps (SPEC § 599).
func TestOrigineReponse(t *testing.T) {
	traefik := func(plus string) string {
		return `{"ClientHost":"192.0.2.10","DownstreamStatus":%d,"Duration":1500000000,` + plus + `"RequestHost":"www.example.org","RequestMethod":"GET","RequestPath":"/a"}`
	}
	nginx := `192.0.2.10 - - [01/Jan/2027:10:00:00 +0100] "GET /a HTTP/1.1" %d 12 "-" "curl/8" 1.500 www.example.org`
	hap := `192.0.2.10:5000 [01/Jan/2027:10:00:00.000] web~ %s %s %d 212 - - %s 1/1/0/0/0 0/0 {www.example.org} "GET /a HTTP/1.1"`
	perso, err := CompilerModele(`$remote_addr "$request" $status $request_time $host up=$upstream_response_time/$upstream_header_time/$upstream_status`)
	if err != nil {
		t.Fatal(err)
	}
	espaces, err := CompilerModele(`$remote_addr "$request" $status $request_time $host $upstream_status $upstream_response_time`)
	if err != nil {
		t.Fatal(err)
	}
	for nom, c := range map[string]struct {
		ligne   string
		serveur string
		modele  *Modele
		origine int
		app     float64
	}{
		"traefik, application lente":     {ligne: fmt.Sprintf(traefik(`"OriginStatus":200,"OriginDuration":1400000000,"OriginContentSize":17,"Overhead":100000000,`), 200), origine: protocole.OrigineApp, app: 1.4},
		"traefik, pas de site":           {ligne: fmt.Sprintf(traefik(`"OriginStatus":0,"OriginDuration":0,"OriginContentSize":0,"Overhead":1500000000,`), 404), origine: protocole.OrigineProxy},
		"traefik d'avant, seul":          {ligne: fmt.Sprintf(traefik(`"Overhead":1500000000,`), 404), origine: protocole.OrigineProxy},
		"traefik, application muette":    {ligne: fmt.Sprintf(traefik(`"OriginStatus":502,"OriginDuration":1400000000,"OriginContentSize":11,`), 502), origine: protocole.OrigineMuette, app: 1.4},
		"traefik, aucune application":    {ligne: fmt.Sprintf(traefik(`"OriginStatus":503,"OriginDuration":20000,"OriginContentSize":20,`), 503), origine: protocole.OrigineMuette, app: 0.00002},
		"traefik, 502 de l'application":  {ligne: fmt.Sprintf(traefik(`"OriginStatus":502,"OriginDuration":1400000000,"OriginContentSize":157,`), 502), origine: protocole.OrigineApp, app: 1.4},
		"traefik, 502 sans taille":       {ligne: fmt.Sprintf(traefik(`"OriginStatus":502,"OriginDuration":1400000000,`), 502), app: 1.4},
		"traefik, code retiré":           {ligne: fmt.Sprintf(traefik(`"Overhead":100000000,`), 200), origine: protocole.OrigineApp, app: 1.4},
		"traefik, champs retirés":        {ligne: fmt.Sprintf(traefik(``), 404)},
		"traefik en texte, seul":         {ligne: `192.0.2.10 - - [01/Jan/2027:10:00:00 +0000] "GET /a HTTP/1.1" 404 19 "-" "-" 1 "-" "-" 0ms`, serveur: "traefik", origine: protocole.OrigineProxy},
		"traefik en texte, service":      {ligne: `192.0.2.10 - - [01/Jan/2027:10:00:00 +0000] "GET /a HTTP/1.1" 200 19 "-" "-" 1 "web@docker" "http://192.0.2.20:80" 3ms`, serveur: "traefik"},
		"nginx sans rien de plus":        {ligne: fmt.Sprintf(nginx, 502), serveur: "nginx"},
		"nginx, application":             {ligne: fmt.Sprintf(nginx, 200) + ` app="1.400" entete="1.390"`, serveur: "nginx", origine: protocole.OrigineApp, app: 1.4},
		"nginx, réponse immédiate":       {ligne: fmt.Sprintf(nginx, 200) + ` app="0.000" entete="0.000"`, serveur: "nginx", origine: protocole.OrigineApp, app: protocole.DureeAppMin},
		"nginx, fichier":                 {ligne: fmt.Sprintf(nginx, 200) + ` app="-" entete="-"`, serveur: "nginx", origine: protocole.OrigineProxy},
		"nginx, muette":                  {ligne: fmt.Sprintf(nginx, 504) + ` app="1.000, 0.400" entete="-, -"`, serveur: "nginx", origine: protocole.OrigineMuette, app: 1.4},
		"nginx, second essai bon":        {ligne: fmt.Sprintf(nginx, 200) + ` app="1.000, 0.400" entete="-, 0.400"`, serveur: "nginx", origine: protocole.OrigineApp, app: 1.4},
		"nginx, 502 de l'application":    {ligne: fmt.Sprintf(nginx, 502) + ` app="0.004" entete="0.004"`, serveur: "nginx", origine: protocole.OrigineApp, app: 0.004},
		"nginx, sans l'en-tête":          {ligne: fmt.Sprintf(nginx, 502) + ` app="0.004"`, serveur: "nginx", app: 0.004},
		"nginx json":                     {ligne: `{"host":"www.example.org","status":"504","request_time":"1.500","upstream_response_time":"1.400","upstream_header_time":""}`, origine: protocole.OrigineMuette, app: 1.4},
		"nginx json, seul":               {ligne: `{"host":"www.example.org","status":404,"request_time":0.001,"upstream_response_time":""}`, origine: protocole.OrigineProxy},
		"nginx json, nombre":             {ligne: `{"host":"www.example.org","status":200,"request_time":1.5,"upstream_response_time":1.4,"upstream_status":200}`, origine: protocole.OrigineApp, app: 1.4},
		"caddy":                          {ligne: `{"request":{"host":"www.example.org","method":"GET","uri":"/a"},"status":502,"duration":0.01}`},
		"format perso":                   {ligne: `192.0.2.10 "GET /a HTTP/1.1" 502 1.500 www.example.org up=1.400/-/502`, modele: perso, origine: protocole.OrigineMuette, app: 1.4},
		"perso sans guillemets":          {ligne: `192.0.2.10 "GET /a HTTP/1.1" 200 0.300 www.example.org 200 0.200`, modele: espaces, origine: protocole.OrigineApp, app: 0.2},
		"perso, deux serveurs":           {ligne: `192.0.2.10 "GET /a HTTP/1.1" 200 0.300 www.example.org 502, 200 0.100, 0.200`, modele: espaces, origine: protocole.OrigineApp, app: 0.3},
		"perso, redirection interne":     {ligne: `192.0.2.10 "GET /a HTTP/1.1" 200 0.300 www.example.org 502 : 200 0.100 : 0.200`, modele: espaces, origine: protocole.OrigineApp, app: 0.3},
		"perso, temps impossible":        {ligne: `192.0.2.10 "GET /a HTTP/1.1" 200 0.300 www.example.org 200 1500000`, modele: espaces, origine: protocole.OrigineApp},
		"haproxy, application":           {ligne: fmt.Sprintf(hap, "app/s1", "0/0/1/1400/1500", 200, "----"), origine: protocole.OrigineApp, app: 1.4},
		"haproxy, trop long":             {ligne: fmt.Sprintf(hap, "app/s1", "0/0/1/-1/1500", 504, "sH--"), origine: protocole.OrigineMuette, app: 1.5},
		"haproxy, aucun serveur":         {ligne: fmt.Sprintf(hap, "app/<NOSRV>", "0/-1/-1/-1/0", 503, "SC--"), origine: protocole.OrigineMuette, app: protocole.DureeAppMin},
		"haproxy, refus":                 {ligne: fmt.Sprintf(hap, "web/<NOSRV>", "0/-1/-1/-1/0", 403, "PR--"), origine: protocole.OrigineProxy},
		"haproxy, visiteur parti":        {ligne: fmt.Sprintf(hap, "app/s1", "0/0/1/-1/1500", 499, "CH--")},
		"npm, application":               {ligne: `[01/Jan/2027:10:00:00 +0000] - 200 200 - GET https www.example.org "/a" [Client 192.0.2.10] [Length 12] [Gzip -] [Sent-to 192.0.2.20] "curl/8" "-"`, serveur: "npm", origine: protocole.OrigineApp},
		"npm, seul":                      {ligne: `[01/Jan/2027:10:00:00 +0000] - - 404 - GET https www.example.org "/a" [Client 192.0.2.10] [Length 12] [Gzip -] [Sent-to 192.0.2.20] "curl/8" "-"`, serveur: "npm", origine: protocole.OrigineProxy},
		"npm, 502 : on ne peut pas dire": {ligne: `[01/Jan/2027:10:00:00 +0000] - 502 502 - GET https www.example.org "/a" [Client 192.0.2.10] [Length 12] [Gzip -] [Sent-to 192.0.2.20] "curl/8" "-"`, serveur: "npm"},
	} {
		a := &Analyseur{Serveur: c.serveur, Modele: c.modele}
		r, ok := a.Analyser(c.ligne)
		if !ok {
			t.Errorf("%s : ligne refusée", nom)
			continue
		}
		if r.Origine != c.origine || math.Abs(r.DureeApp-c.app) > 1e-9 {
			t.Errorf("%s : origine %d, %g s ; voulu %d, %g s (%s)", nom, r.Origine, r.DureeApp, c.origine, c.app, a.Format)
		}
		if r.Hote != "www.example.org" && c.serveur != "traefik" {
			t.Errorf("%s : site %q", nom, r.Hote)
		}
	}
}

// Sans $request_time, le temps de l'application sert de durée : sa part n'est
// pas dite (elle ferait toujours 100 %).
func TestOrigineSansDureeTotale(t *testing.T) {
	m, err := CompilerModele(`$remote_addr "$request" $status $upstream_response_time $host`)
	if err != nil {
		t.Fatal(err)
	}
	r, ok := m.Lire(`192.0.2.10 "GET /a HTTP/1.1" 200 1.400 www.example.org`)
	if !ok || r.Duree != 1.4 || r.DureeApp != 0 || r.Origine != protocole.OrigineApp {
		t.Errorf("%v %+v", ok, r)
	}
}

// Une ligne conseillée reste lue comme avant par un agent d'avant : les
// champs ajoutés sont après le nom du site, et n'ont pas l'air d'une durée.
func TestChampsAmontSansEffet(t *testing.T) {
	avec := decouper(`1.500 www.example.org app="0.012, 0.400" entete="-"`, nil)
	r := Requete{Duree: -1}
	champsEnPlus(&r, avec, "nginx") // sans champsAmont : l'ancien agent
	if r.Duree != 1.5 || r.Hote != "www.example.org" {
		t.Errorf("durée %g, site %q", r.Duree, r.Hote)
	}
}

func valeurs(b *metrics.Batch) map[string]float64 {
	out := map[string]float64{}
	for _, s := range b.Samples {
		cle := s.Name
		for _, l := range s.Labels[:s.N] {
			if l.Name == "part" || l.Name == "origine" {
				cle += "/" + l.Value
			}
		}
		out[cle] += s.Value
	}
	return out
}

func TestCompteursOrigine(t *testing.T) {
	c := NouveauxCompteurs()
	lot := func() map[string]float64 {
		b := &metrics.Batch{}
		c.Collecter(b)
		return valeurs(b)
	}
	c.Ajouter(&Requete{Hote: "a.example.org", Code: 200, Duree: 1}, "nginx")
	if v := lot(); len(v) == 0 || v["mirador_web_app_secondes_total/total"] != 0 || func() bool { _, ok := v["mirador_web_5xx_total/muette"]; return ok }() {
		t.Errorf("journal qui ne dit rien : %v", v)
	}
	c.Ajouter(&Requete{Hote: "a.example.org", Code: 200, Duree: 2, Origine: protocole.OrigineApp, DureeApp: 1.5}, "nginx")
	c.Ajouter(&Requete{Hote: "a.example.org", Code: 404, Duree: 0.5, Origine: protocole.OrigineProxy}, "nginx")
	c.Ajouter(&Requete{Hote: "a.example.org", Code: 502, Duree: 1, Origine: protocole.OrigineMuette, DureeApp: 1}, "nginx")
	c.Ajouter(&Requete{Hote: "a.example.org", Code: 500, Duree: -1, Origine: protocole.OrigineApp}, "nginx")
	c.Ajouter(&Requete{Hote: "a.example.org", Code: 101, Duree: 900, Origine: protocole.OrigineApp, DureeApp: 900}, "nginx") // WebSocket : pas un temps
	v := lot()
	for cle, veut := range map[string]float64{"mirador_web_app_secondes_total/application": 2.5, "mirador_web_app_secondes_total/total": 3.5,
		"mirador_web_5xx_total/muette": 1, "mirador_web_5xx_total/application": 1, "mirador_web_5xx_total/proxy": 0} {
		if x, ok := v[cle]; !ok || math.Abs(x-veut) > 1e-9 {
			t.Errorf("%s = %g (%v), voulu %g", cle, x, ok, veut)
		}
	}
}

// Un journal qui ne donne jamais le temps de l'application (Traefik en texte,
// NPM) n'en dit pas la part, même quand le proxy répond parfois seul.
func TestPartInconnue(t *testing.T) {
	c := NouveauxCompteurs()
	lot := func() map[string]float64 {
		b := &metrics.Batch{}
		c.Collecter(b)
		return valeurs(b)
	}
	c.Ajouter(&Requete{Hote: "a.example.org", Code: 200, Duree: 3}, "traefik")
	c.Ajouter(&Requete{Hote: "a.example.org", Code: 401, Duree: 0.5, Origine: protocole.OrigineProxy}, "traefik")
	if v := lot()["mirador_web_app_secondes_total/total"]; v != 0 {
		t.Errorf("part donnée sans la connaître : total %g s", v)
	}
}
