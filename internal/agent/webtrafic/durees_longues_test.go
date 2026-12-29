// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
)

// SPEC § 445 : la durée d'un WebSocket n'est pas un temps de réponse ; la
// requête reste comptée. Au-delà de 2,5 s : tranches de 5, 10 et 30 s.
func TestDureesLongues(t *testing.T) {
	c := NouveauxCompteurs()
	rs := []*Requete{
		{Hote: "a.fr", Code: 200, Methode: "CONNECT", Duree: 900},
		{Hote: "a.fr", Code: 200, Duree: 0.03}, {Hote: "a.fr", Code: 200, Duree: 4},
		{Hote: "a.fr", Code: 200, Duree: 20}, {Hote: "a.fr", Code: 200, Duree: 45},
		{Hote: "a.fr", Code: 101, Duree: 600},
	}
	w := captureDirecte(rs)
	for _, r := range rs {
		c.Ajouter(r, "traefik")
	}
	s := c.sites[[2]string{"a.fr", "traefik"}]
	if s.nbDuree != 4 || s.requetes[4] != 1 || s.requetes[0] != 5 {
		t.Errorf("compteurs : %+v", s)
	}
	if s.duree[2] != 1 || s.duree[8] != 1 || s.duree[10] != 1 || s.duree[11] != 1 {
		t.Errorf("seaux : %v", s.duree)
	}
	d := w.Sites[0]
	if d.Seaux[8] != 3 || len(d.Longs) != 3 || d.Longs[0] != 1 || d.Longs[1] != 0 || d.Longs[2] != 1 {
		t.Errorf("direct : %+v", d)
	}
	if err := w.Valider(); err != nil {
		t.Error(err)
	}
	for _, x := range [][]int{{1}, {4, 0, 0}, {2, 2, 0}, {-1, 0, 0}} {
		f := protocole.DirectWeb{Sites: []protocole.DirectWebSite{{Seaux: d.Seaux, Longs: x}}}
		if f.Valider() == nil {
			t.Errorf("%v accepté", x)
		}
	}
}

func captureDirecte(rs []*Requete) *protocole.DirectWeb {
	l := &Lecteur{}
	l.ReleverDirect(true)
	for _, r := range rs {
		l.direct.ajouter(r, "traefik", &Options{}, time.Unix(1_700_000_000, 0))
	}
	return l.ReleverDirect(true)
}

// Pages de métriques : WebSocket et flux écartés ; pas de borne au-delà de
// celles du serveur web (Traefik s'arrête à 5 s).
func TestRepliDureesLongues(t *testing.T) {
	page := ""
	for _, x := range [][3]string{{"200", "http", "10"}, {"101", "websocket", "7"}, {"200", "sse", "5"}} {
		etq := `traefik_router_request_duration_seconds_%s{code="` + x[0] + `",method="GET",protocol="` + x[1] + `",router="cloud@docker",service="c"`
		page += strings.Replace(etq, "%s", "bucket", 1) + `,le="0.1"} ` + map[bool]string{true: "10", false: "0"}[x[1] == "http"] + "\n" +
			strings.Replace(etq, "%s", "bucket", 1) + `,le="5"} ` + map[bool]string{true: "10", false: "0"}[x[1] == "http"] + "\n" +
			strings.Replace(etq, "%s", "bucket", 1) + `,le="+Inf"} ` + x[2] + "\n" +
			strings.Replace(etq, "%s", "count", 1) + `} ` + x[2] + "\n"
	}
	sites, err := lireMetriquesWeb(strings.NewReader(page), "traefik", nil)
	if err != nil || len(sites) != 1 {
		t.Fatalf("%v %+v", err, sites)
	}
	s := sites[0]
	if s.nb != 10 || s.cumul[3] != 10 || somme(s.requetes) != 22 || s.bornes != 9 {
		t.Errorf("%+v", s)
	}
}

// SPEC § 446 : la ligne de configuration entière est acceptée.
func TestExtraireModele(t *testing.T) {
	const f = `$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent" $request_time $host`
	for _, c := range [][2]string{
		{`log_format mirador '` + f + `'; access_log /var/log/nginx/access.log mirador;`, f},
		{`log_format  main escape=default '$status ' '$host';`, `$status $host`},
		{`LogFormat "%h %>s \"%r\"" mirador`, `%h %>s \"%r\"`},
		{f, f}, {`'$status'`, `'$status'`}, {`log_format mirador '$status`, `log_format mirador '$status`}, {"log_format", "log_format"},
	} {
		if g := ExtraireModele(c[0]); g != c[1] {
			t.Errorf("%s\n → %s", c[0], g)
		}
	}
	// Valeur déjà enregistrée en entier par un ancien serveur : lue aussi.
	m, err := CompilerModele(`log_format mirador '` + f + `'; access_log /var/log/nginx/access.log mirador;`)
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := m.Lire(`192.0.2.1 - - [27/Dec/2026:10:00:00 +0100] "GET /SOGo/ HTTP/2.0" 200 12 "-" "curl/8.0" 0.125 mail.exemple.fr`); !ok || r.Duree != 0.125 || r.Hote != "mail.exemple.fr" {
		t.Errorf("%+v %v", r, ok)
	}
}

// SPEC § 463 : un agent mirador qui attend sa configuration (40 s, voulu)
// n'est pas une réponse lente. Requête comptée ; ligne réelle de Traefik.
func TestAttenteAgentMirador(t *testing.T) {
	c := NouveauxCompteurs()
	an := Analyseur{Serveur: "traefik"}
	for _, chemin := range []string{"/api/agent/v1/config", "/api/agent/v1/config?attendre=40", "/mirador/api/agent/v1/config", "/api/agent/v1/metrics", "/config"} {
		r, ok := an.Analyser(`{"DownstreamStatus":304,"Duration":40000000000,"RequestHost":"m.example.org","RequestMethod":"GET","RequestPath":"` + chemin + `"}`)
		if !ok {
			t.Fatal(chemin)
		}
		c.Ajouter(&r, "traefik")
	}
	if s := c.sites[[2]string{"m.example.org", "traefik"}]; s.requetes[1]+s.requetes[4] != 5 || s.nbDuree != 2 {
		t.Errorf("%+v", s)
	}
}

// SPEC § 542 : une page de mirador gardée ouverte pour se mettre à jour toute
// seule n'est pas lente ; « plus lent que » ne la montre pas en direct.
func TestFluxMiradorPasLents(t *testing.T) {
	c := NouveauxCompteurs()
	an := Analyseur{Serveur: "traefik"}
	d := &Lecteur{}
	d.direct.suivant.Store(&protocole.FiltreDirect{LentMs: 1000})
	d.ReleverDirect(true)
	for _, chemin := range []string{"/changes?blocs=alertes", "/machines/web1/live", "/web-traffic/live", "/lent"} {
		r, ok := an.Analyser(`{"DownstreamStatus":200,"Duration":600000000000,"RequestHost":"m.example.org","RequestMethod":"GET","RequestPath":"` + chemin + `"}`)
		if !ok {
			t.Fatal(chemin)
		}
		c.Ajouter(&r, "traefik")
		d.direct.ajouter(&r, "traefik", &Options{}, time.Unix(1_700_000_000, 0))
	}
	if w := d.ReleverDirect(true); len(w.Lignes) != 1 || w.Lignes[0].Chemin != "/lent" {
		t.Errorf("en direct : %+v", w.Lignes)
	}
	if s := c.sites[[2]string{"m.example.org", "traefik"}]; s.requetes[0] != 4 || s.nbDuree != 1 {
		t.Errorf("%+v", s)
	}
}
