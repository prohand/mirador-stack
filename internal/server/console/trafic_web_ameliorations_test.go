// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/traficweb"
)

// Améliorations du trafic web (SPEC § 219.17).

// Filtre Pays : appliqué par le serveur seul (GeoIP), compte exact quand
// toutes les lignes sont là, estimé sinon.
func TestLecteurRQPays(t *testing.T) {
	x := &lecteurRQ{pays: "FR", k: cumulTW{pays: func(c string) string {
		if strings.HasPrefix(c, "198.51.100.") {
			return drapeau("FR")
		}
		return drapeau("DE")
	}}}
	fr := protocole.DirectLigne{T: 1, Site: "a", Code: 200, Client: "198.51.100.7"}
	de := protocole.DirectLigne{T: 2, Site: "a", Code: 200, Client: "203.0.113.9"}
	var s secondeRQ
	x.ajouter(&s, "vps", &protocole.DirectWeb{Vues: 3, Requetes: true, Retenues: 3, Lignes: []protocole.DirectLigne{fr, de, fr}})
	if s.N != 2 || s.Approx || len(s.Lignes) != 2 || s.Lignes[0].Pays != drapeau("FR") {
		t.Fatalf("pays, toutes les lignes : %+v", s)
	}
	s = secondeRQ{}
	x.ajouter(&s, "vps", &protocole.DirectWeb{Vues: 100, Requetes: true, Retenues: 100, Lignes: []protocole.DirectLigne{fr, de}})
	if s.N != 50 || !s.Approx || len(s.Lignes) != 1 {
		t.Fatalf("pays, échantillon : %+v", s)
	}
	if codeDrapeau(drapeau("FR")) != "FR" || codeDrapeau("FR") != "" || codeDrapeau("") != "" {
		t.Error("codeDrapeau")
	}
	if lirePaysRQ(url.Values{"pays": {" fr "}}) != "FR" || lirePaysRQ(url.Values{"pays": {"FRA"}}) != "" || lirePaysRQ(url.Values{"pays": {"1Z"}}) != "" {
		t.Error("lirePaysRQ")
	}
}

// « Créer une alerte » : règle préparée d'après le filtre, valide, valeurs
// échappées.
func TestRegleDepuisRQ(t *testing.T) {
	for _, c := range []struct {
		v             url.Values
		nom, contient string
	}{
		{url.Values{"site": {"a.example.org"}, "codes": {"5xx"}, "machine": {"vps"}}, "WebCodes5xxAExampleOrg",
			`rate(mirador_web_requetes_total{instance="vps",site="a.example.org",classe="5xx"}[5m])) * 60 > 30`},
		{url.Values{"codes": {"err"}}, "WebErreurs", `{classe=~"4xx|5xx"}`},
		{url.Values{"codes": {"502"}}, "WebCodes5xx", `{classe="5xx"}`},
		{url.Values{"site": {`x"} or vector(1) #`}}, "WebRequetesXOrVector1", `{site="x\"} or vector(1) #"}`},
		{url.Values{"lent": {"800"}, "site": {"a"}}, "WebLentA", `histogram_quantile(0.95, sum by (instance, site, serveur, le) (rate(mirador_web_duree_secondes_bucket{site="a"}[10m]))) > 0.8`},
		{url.Values{}, "WebRequetes", `rate(mirador_web_requetes_total{}[5m])) * 60 > 600`},
	} {
		r := regleDepuisRQ(c.v)
		if r.Nom != c.nom || !strings.Contains(r.Expr, c.contient) {
			t.Errorf("%v : %q, %s", c.v, r.Nom, r.Expr)
		}
		if _, err := r.Valider(); err != nil {
			t.Errorf("%v : règle refusée : %v (%s)", c.v, err, r.Expr)
		}
	}
}

// Boutons en haut d'une alerte du trafic web : vers la page Requêtes
// HTTP déjà filtrée.
func TestLiensAlerteWeb(t *testing.T) {
	q := &req{r: httptest.NewRequest(http.MethodGet, "/", nil), l: i18n.FR}
	e := labels.FromStrings("instance", "vps", "site", "a.example.org", "serveur", "nginx")
	l := liensAlerteWeb(q, "TraficWebErreurs", e)
	if len(l) != 2 || l[0][1] != "/web-traffic/requests?codes=5xx&machine=vps&site=a.example.org" {
		t.Fatalf("erreurs : %v", l)
	}
	if l = liensAlerteWeb(q, "TraficWebLent", e); !strings.Contains(l[0][1], "lent=800") {
		t.Errorf("lent : %v", l)
	}
	scan := labels.FromStrings("instance", "vps", "adresse", "203.0.113.9")
	if l = liensAlerteWeb(q, "TraficWebScan", scan); !strings.Contains(l[0][1], "client=203.0.113.9") {
		t.Errorf("scan : %v", l)
	}
	if l = liensAlerteWeb(q, "DisquePlein", e); len(l) != 0 {
		t.Errorf("autre règle : %v", l)
	}
}

// Page Requêtes HTTP : carte « Bloquer » (commandes, liste de blocage),
// « Créer une alerte », barre repliable, vue « Erreurs 5xx (24 h) ».
func TestRequetesHTTPAmeliorations(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "vps")
	b.metriquesSimulees(t, seriesTraficWebTest())
	ctx := context.Background()
	if _, err := b.db.Exec(`UPDATE machines SET version_agent = '0.8.0', capacites = 'surveillance,direct,web' WHERE nom = 'vps'`); err != nil {
		t.Fatal(err)
	}
	v := url.Values{"csrf": {b.csrf(cl, "/settings/features")}, "action": {"fonctions"}, "module_trafic_web": {"1"}}
	if code, _, _ := b.post(cl, "/settings/features", v); code != http.StatusSeeOther {
		t.Fatalf("modules : %d", code)
	}
	// Bloquer : seulement pour une adresse entière ; commandes à copier.
	_, corps, _ := b.get(cl, "/web-traffic/requests?client=198.51.100.")
	if strings.Contains(corps, "rq-bloquer") {
		t.Error("carte Bloquer pour un début d'adresse")
	}
	_, corps, _ = b.get(cl, "/web-traffic/requests?client=198.51.100.7&site=a.example.org&codes=5xx")
	corps = html.UnescapeString(corps)
	for _, a := range []string{"Bloquer 198.51.100.7", "sudo nft add element inet mirador_manuel v4 '{ 198.51.100.7 timeout 7d }'",
		"sudo iptables -I INPUT -s 198.51.100.7 -j DROP", "sudo iptables -I DOCKER-USER -s 198.51.100.7 -j DROP",
		"type filter hook forward priority -10", "Liste de blocage désactivée", `data-rq-plier`, "Filtres (3)",
		`/rules/new?codes=5xx&depuis=requetes&site=a.example.org#perso`, "Créer une alerte*"} {
		if !strings.Contains(corps, a) {
			t.Errorf("page : %q absent", a)
		}
	}
	if _, c, _ := b.get(cl, "/web-traffic/requests?client=2001:db8::7"); !strings.Contains(c, "ip6tables -I INPUT -s 2001:db8::7") ||
		!strings.Contains(c, "mirador_manuel v6") {
		t.Error("IPv6 : ip6tables ou ensemble v6 absent")
	}
	// Zone IPv6 : un nom d'interface garde la carte et ses commandes.
	for _, zone := range []string{"eth0", "3", "br-lan", "eth0.100", "veth_a", "wg+home", "wg=home", "vm@if2", "-x", "=x"} {
		ip := "fe80::1%" + zone
		_, c, _ := b.get(cl, "/web-traffic/requests?client="+url.QueryEscape(ip))
		c = html.UnescapeString(c)
		for _, a := range []string{"Bloquer " + ip + "<", "mirador_manuel v6 '{ " + ip + " timeout 7d }'", "mirador_manuel v6 '{ " + ip + " }'",
			"sudo ip6tables -I INPUT -s " + ip + " -j DROP", "sudo ip6tables -D DOCKER-USER -s " + ip + " -j DROP"} {
			if !strings.Contains(c, a) {
				t.Errorf("zone %q : %q absent", zone, a)
			}
		}
	}
	// Zone avec un caractère de shell : pas de carte ; la page s'ouvre et le
	// filtre reste.
	zones := []string{"$(id)", "$(id${IFS}-u|sh)", "x' }'; id #", "é"}
	for _, r := range " \u00a0'\"$`;|&<>(){}\\#*?[]!~%,/:^" {
		zones = append(zones, string(r)+"x", "eth0"+string(r)+"x")
	}
	for _, zone := range zones {
		ip := "fe80::1%" + zone
		code, c, _ := b.get(cl, "/web-traffic/requests?client="+url.QueryEscape(ip))
		if code != http.StatusOK || strings.Contains(c, "rq-bloquer") || strings.Contains(c, "sudo ") {
			t.Errorf("zone %q : code %d ou carte Bloquer présente", zone, code)
		}
		if c = html.UnescapeString(c); !strings.Contains(c, `name="client" value="`+ip+`"`) || !strings.Contains(c, "Filtres (1)") {
			t.Errorf("zone %q : filtre client perdu", zone)
		}
	}
	// Règle pré-remplie : rien n'est enregistré.
	_, corps, _ = b.get(cl, "/rules/new?codes=5xx&depuis=requetes&site=a.example.org")
	if !strings.Contains(html.UnescapeString(corps), `classe="5xx"`) || !strings.Contains(corps, `value="WebCodes5xxAExampleOrg"`) {
		t.Error("règle non pré-remplie")
	}
	if rs, _ := alertes.ListerRegles(ctx, b.c.db); func() bool {
		for _, r := range rs {
			if r.Nom == "WebCodes5xxAExampleOrg" {
				return true
			}
		}
		return false
	}() {
		t.Error("règle enregistrée sans « Enregistrer »")
	}

	// Liste de blocage publiée : ajout à la main (7 jours), adresse
	// protégée refusée, retrait.
	if err := b.c.ecrireBlocage(ctx, ReglageBlocage{Actif: true, MinPareFeux: 2, MinBlocages: 500, Jours: 7}, "test", "test", "", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	_, corps, _ = b.get(cl, "/web-traffic/requests?client=198.51.100.7")
	if !strings.Contains(corps, "Ajouter à la liste de blocage (7 jours)") {
		t.Fatal("bouton « Ajouter à la liste de blocage » absent")
	}
	ajouter := func(ip string) http.Header {
		v := url.Values{"csrf": {b.csrf(cl, "/web-traffic/requests")}, "action": {"ajouter"}, "ip": {ip},
			"retour": {"/web-traffic/requests?client=" + ip}}
		_, _, h := b.post(cl, "/blocked-flows/block", v)
		return h
	}
	if h := ajouter("198.51.100.7"); !strings.HasPrefix(h.Get("Location"), "/web-traffic/requests?client=198.51.100.7") {
		t.Errorf("retour : %q", h.Get("Location"))
	}
	ajouter("192.168.1.2") // LAN : jamais
	ajouter("not-an-ip")
	r := b.c.lireBlocage(ctx)
	if len(r.Ajouts) != 1 || r.Ajouts[0].IP != "198.51.100.7" || r.Ajouts[0].Jusqu != b.h.maintenant().Add(7*24*time.Hour).Unix() {
		t.Fatalf("ajouts : %+v", r.Ajouts)
	}
	if l, err := b.c.calculerBlocage(ctx, r, b.h.maintenant()); err != nil || len(l.Publiees) != 1 || l.Publiees[0] != "198.51.100.7" {
		t.Fatalf("liste : %v", l)
	}
	if l, err := b.c.calculerBlocage(ctx, r, b.h.maintenant().Add(8*24*time.Hour)); err != nil || len(l.Publiees) != 0 {
		t.Errorf("ajout fini encore bloqué : %v", l)
	}
	if _, c, _ := b.get(cl, "/web-traffic/requests?client=198.51.100.7"); !strings.Contains(c, "Déjà ajoutée (7 jours).") {
		t.Error("« Déjà ajoutée » absent")
	}
	if _, c, _ := b.get(cl, "/blocked-flows?vue=blocage"); !strings.Contains(c, "Adresses publiées (1)") || !strings.Contains(c, `name="ip" value="198.51.100.7"`) {
		t.Error("carte Liste de blocage : ajout absent")
	}
	b.post(cl, "/blocked-flows/block", url.Values{"csrf": {b.csrf(cl, "/blocked-flows?vue=blocage")}, "action": {"retirer"}, "ip": {"198.51.100.7"}})
	if r := b.c.lireBlocage(ctx); len(r.Ajouts) != 0 {
		t.Errorf("retrait : %+v", r.Ajouts)
	}

	// Erreurs 5xx 24 h : coupé par défaut (pas de vue) ; coché : vue avec
	// les lignes gardées ; décoché : effacées.
	if _, c, _ := b.get(cl, "/web-traffic/requests"); strings.Contains(c, "Erreurs 5xx (24 h)") {
		t.Error("vue 24 h proposée réglage coupé")
	}
	detail := func(erreurs bool) {
		v := url.Values{"csrf": {b.csrf(cl, "/settings/web-traffic")}, "detail": {"1"}, "adresses": {""}, "retour": {"/settings/web-traffic"}}
		if erreurs {
			v.Set("erreurs_24h", "1")
		}
		if code, _, _ := b.post(cl, "/web-traffic/detail", v); code != http.StatusSeeOther {
			t.Fatalf("réglage : %d", code)
		}
	}
	detail(true)
	if reg, _ := traficweb.Lire(ctx, b.c.db); !reg.Erreurs24h {
		t.Fatal("réglage non gardé")
	}
	id, _ := flotte.IDMachine(ctx, b.c.db, "vps")
	t0 := b.h.maintenant()
	if err := traficweb.EnregistrerErreurs(ctx, b.c.db, id, []protocole.DirectLigne{
		{T: t0.Add(-time.Hour).UnixMilli(), Site: "a.example.org", Methode: "POST", Chemin: "/api/<x>", Code: 502, Duree: 1.5, Octets: 10, Client: "198.51.100.7", Logiciel: "curl"},
		{T: t0.Add(-2 * time.Hour).UnixMilli(), Site: "b.example.org", Methode: "GET", Chemin: "/", Code: 503, Duree: -1, Octets: -1, Client: "203.0.113.9", Logiciel: "-"},
	}, 4, t0); err != nil {
		t.Fatal(err)
	}
	_, corps, _ = b.get(cl, "/web-traffic/requests?vue=24h")
	for _, a := range []string{"Erreurs 5xx (24 h)", "2 erreurs 5xx", "4 autres non gardées", "/api/&lt;x&gt;", "1,50 s",
		`href="/web-traffic/requests?site=b.example.org&amp;vue=24h"`, `name="vue" value="24h"`,
		// Couleurs des logs (SPEC § 234.4) : méthode et client repérés.
		`<td class="tw-tel-cache rq-me">`, `<td class="tw-tel-cache rq-cl">`} {
		if !strings.Contains(corps, a) {
			t.Errorf("vue 24 h : %q absent", a)
		}
	}
	if strings.Contains(corps, `data-rq="/web-traffic/requests/live`) {
		t.Error("vue 24 h : flux ouvert")
	}
	if _, c, _ := b.get(cl, "/web-traffic/requests?vue=24h&client=203.0.113.9"); !strings.Contains(c, "1 erreur 5xx") {
		t.Error("vue 24 h : filtre client")
	}
	detail(false)
	if ls, _, _ := traficweb.ListerErreurs(ctx, b.c.db, 0, "", t0, 10, nil, nil); len(ls) != 0 {
		t.Errorf("décoché : %d lignes gardées", len(ls))
	}
	if _, c, _ := b.get(cl, "/web-traffic/requests?vue=24h"); strings.Contains(c, "Erreurs 5xx (24 h)") {
		t.Error("vue 24 h toujours là réglage coupé")
	}
}
