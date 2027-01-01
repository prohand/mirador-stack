// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/stockage"
)

// Trafic web de la démo (DEMO_TRAFIC_WEB=1) : trois serveurs web en plus, le
// module coché et des requêtes inventées, en direct. Sert aux captures du site.
// Noms et adresses réservés aux exemples (example.com, 198.51.100.0/24…).

type siteWebDemo struct {
	machine, site, serveur string
	poids                  int
	chemins                []string
}

var sitesWebDemo = []siteWebDemo{
	{"web-01", "shop.example.com", "nginx", 34, []string{"/", "/cart", "/products/…", "/static/js/app.js", "/static/css/site.css", "/search", "/account/login"}},
	{"web-01", "api.example.com", "nginx", 24, []string{"/v1/orders", "/v1/orders/…", "/v1/products", "/health", "/v1/customers/…"}},
	{"edge-01", "cloud.example.net", "traefik", 22, []string{"/index.php/apps/files/", "/remote.php/dav/files/…", "/status.php", "/ocs/v2.php/apps/notifications/…"}},
	{"web-02", "www.example.org", "caddy", 20, []string{"/", "/blog/…", "/feed.xml", "/images/logo.svg", "/about", "/contact"}},
}

// Les premières adresses reviennent plus souvent ; pays : voir plagesDemo.
var clientsWebDemo = []string{"198.51.100.7", "198.51.100.23", "198.51.100.142", "203.0.113.66", "203.0.113.9", "192.0.2.180", "192.0.2.41", "2001:db8::4a"}

var logicielsWebDemo = []string{"Chrome", "Chrome", "Chrome", "Chrome mobile", "Chrome mobile", "Firefox", "Firefox", "Safari", "Safari mobile", "Edge", "robot Googlebot", "robot bingbot", "curl"}

// requeteWebDemo : une requête plausible.
func requeteWebDemo(r *rand.Rand, x siteWebDemo, t int64) protocole.DirectLigne {
	l := protocole.DirectLigne{T: t, Site: x.site, Methode: "GET", Chemin: x.chemins[r.IntN(len(x.chemins))], Code: 200,
		Duree: 0.004 + r.ExpFloat64()*0.022, Octets: 2000 + int64(r.ExpFloat64()*22000),
		Client: clientsWebDemo[min(r.IntN(len(clientsWebDemo)), r.IntN(len(clientsWebDemo)))], Logiciel: logicielsWebDemo[r.IntN(len(logicielsWebDemo))]}
	if r.IntN(9) == 0 {
		l.Methode = "POST"
	}
	switch n := r.IntN(1000); {
	case n < 4:
		l.Code, l.Duree = []int{502, 504, 500}[r.IntN(3)], 0.8+r.Float64()
	case n < 50:
		l.Code, l.Octets = []int{404, 404, 401, 403}[r.IntN(4)], 560
	case n < 130:
		l.Code, l.Octets = []int{304, 304, 301}[r.IntN(3)], 0
	}
	// Qui a répondu (SPEC § 599) ; Caddy ne le dit pas.
	switch {
	case x.serveur == "caddy":
	case l.Code == 502 || l.Code == 504:
		l.Origine, l.DureeApp = protocole.OrigineMuette, l.Duree
	case l.Code == 301 || l.Code == 403:
		l.Origine = protocole.OrigineProxy
	default:
		l.Origine, l.DureeApp = protocole.OrigineApp, l.Duree*(0.8+0.19*r.Float64())
	}
	return l
}

// releveWebDemo : une seconde de trafic d'une machine, comme un agent.
func releveWebDemo(r *rand.Rand, machine, filtre string, t int64) *protocole.DirectWeb {
	w := &protocole.DirectWeb{Requetes: true, Filtre: filtre}
	f := protocole.LireEnteteFiltre(filtre)
	var comptes [5]map[string]*protocole.DirectCompte
	for i := range comptes {
		comptes[i] = map[string]*protocole.DirectCompte{}
	}
	for _, x := range sitesWebDemo {
		if x.machine != machine {
			continue
		}
		s := protocole.DirectWebSite{Site: x.site, Serveur: x.serveur}
		for range x.poids*7/10 + r.IntN(x.poids*6/10) {
			l := requeteWebDemo(r, x, t-r.Int64N(1000))
			w.Vues++
			s.Classes[l.Code/100-2]++
			s.Envoye += l.Octets
			k := 0
			for k < len(protocole.DirectWebBornes) && l.Duree > protocole.DirectWebBornes[k] {
				k++
			}
			s.Seaux[k]++
			if k == len(protocole.DirectWebBornes) { // au-delà de 2,5 s : détail
				if s.Longs == nil {
					s.Longs = make([]int, protocole.DirectWebNbLongs)
				}
				if i := slices.IndexFunc(protocole.DirectWebBornesLongues[:], func(b float64) bool { return l.Duree <= b }); i >= 0 {
					s.Longs[i]++
				}
			}
			for i, nom := range []string{l.Chemin, l.Client, l.Logiciel, l.Methode, fmt.Sprint(l.Code)} {
				c := comptes[i][nom]
				if c == nil {
					c = &protocole.DirectCompte{Nom: nom}
					comptes[i][nom] = c
				}
				c.N++
				if l.Code/100 == 4 {
					c.E4xx++
				}
			}
			if f.Accepte(&l) {
				w.Retenues++
				w.Lignes = append(w.Lignes, l)
			}
		}
		w.Sites = append(w.Sites, s)
	}
	for i, l := range []*[]protocole.DirectCompte{&w.Chemins, &w.Clients, &w.Logiciels, &w.Methodes, &w.Codes} {
		for _, c := range comptes[i] {
			*l = append(*l, *c)
		}
		slices.SortFunc(*l, func(a, b protocole.DirectCompte) int { return b.N - a.N })
		*l = (*l)[:min(len(*l), protocole.DirectWebListe)]
	}
	slices.SortFunc(w.Lignes, func(a, b protocole.DirectLigne) int { return int(a.T - b.T) })
	return w
}

// webDemo : machines, module, journaux suivis, puis un relevé par seconde
// tant qu'une page regarde.
func webDemo(ctx context.Context, t *testing.T, s *Serveur, now time.Time, historique []stockage.Serie) (series []stockage.Serie) {
	if os.Getenv("DEMO_TRAFIC_WEB") == "" {
		return nil
	}
	if _, err := s.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('modules', '{"actifs":["trafic_web"]}', ?, 'demo')`, now.Unix()); err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{}
	for _, x := range sitesWebDemo {
		if ids[x.machine] == 0 {
			res, err := s.db.Exec(`INSERT INTO machines(nom, statut, cree_le, vu_le, site, env, groupe, version_agent, architecture, derniere_ip, capacites)
				VALUES (?, 'approuvee', ?, ?, 'bureau', 'vm', 'web', '0.23.0', 'amd64', '192.0.2.1', ?)`, x.machine, now.Unix()-86400, now.Unix(), protocole.Capacites)
			if err != nil {
				t.Fatal(err)
			}
			ids[x.machine], _ = res.LastInsertId()
		}
		serie := func(nom string, f func(k int) float64, etq ...string) {
			sr := stockage.Serie{Labels: []stockage.Label{{Nom: "__name__", Valeur: nom}, {Nom: "instance", Valeur: x.machine}}}
			for j := 0; j+1 < len(etq); j += 2 {
				sr.Remplacer(etq[j], etq[j+1])
			}
			for k := range 120 {
				sr.Points = append(sr.Points, stockage.Point{T: now.Add(time.Duration(k-119) * time.Minute).UnixMilli(), V: f(k)})
			}
			series = append(series, sr)
		}
		source := "fichier:/var/log/" + x.serveur + "/access.log"
		if x.serveur == "traefik" {
			source = "docker:traefik"
		}
		un := func(int) float64 { return 1 }
		serie("node_uname_info", un)
		serie("mirador_web_source_info", un, "source", source, "serveur", x.serveur, "format", "json", "etat", "lu", "duree", "1", "hote", "1")
		if x.serveur == "nginx" { // journal sans durée ni site (SPEC § 446)
			serie("mirador_web_source_info", un, "source", "docker:mailcowdockerized-nginx-mailcow-1", "serveur", "nginx", "format", "combined", "etat", "lu", "duree", "0", "hote", "0")
		}
		serie("mirador_web_source_lignes_total", func(k int) float64 { return float64(k * x.poids * 60) }, "source", source, "resultat", "reconnues")
	}
	if err := s.met.Ecrire(ctx, series); err != nil {
		t.Fatal(err)
	}
	classementsWebDemo(ctx, t, s, now)
	series = append(series, historique...)
	go func() {
		r := rand.New(rand.NewPCG(3, 9))
		for range time.Tick(time.Second) {
			for nom, id := range ids {
				if s.direct.Reste(id) > 0 {
					t := time.Now().UnixMilli()
					s.direct.Recevoir(id, protocole.Direct{T: t, Web: releveWebDemo(r, nom, s.direct.Filtre(id), t)})
				}
			}
		}
	}()
	return series
}
