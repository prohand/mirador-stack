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
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/direct"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/traficweb"
)

// Application ou proxy (SPEC § 599), chiffres cliquables (§ 600), 30 jours (§ 603).
func TestTraficWebOrigine(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "web1")
	b.post(cl, "/settings/features", url.Values{"csrf": {b.csrf(cl, "/settings/features")}, "action": {"fonctions"}, "module_trafic_web": {"1"}})
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	fin := b.h.maintenant()
	sites := []struct {
		site        string
		erreurs     float64
		muette, app float64 // parts des 5xx et du temps ; -1 : le journal ne le dit pas
	}{{"appli.exemple.fr", 0.2, 0.75, 0.9}, {"proxy.exemple.fr", 0, 0, 0.1}, {"caddy.exemple.fr", 0.2, -1, -1}}
	n := 0.0
	for ts := fin.Add(-29 * 24 * time.Hour); !ts.After(fin); ts = ts.Add(4 * time.Minute) {
		n += 80
		app := db.Appender(context.Background())
		for _, s := range sites {
			pose := func(v float64, nom string, plus ...string) {
				_, _ = app.Append(0, labels.FromStrings(append([]string{"__name__", nom, "instance", "web1", "site", s.site, "serveur", "nginx"}, plus...)...), ts.UnixMilli(), v)
			}
			pose(n*(1-s.erreurs), "mirador_web_requetes_total", "classe", "2xx")
			pose(n*s.erreurs, "mirador_web_requetes_total", "classe", "5xx")
			pose(n/2, "mirador_web_duree_secondes_bucket", "le", "0.5")
			pose(n, "mirador_web_duree_secondes_bucket", "le", "2.5")
			pose(n, "mirador_web_duree_secondes_bucket", "le", "+Inf")
			if s.app >= 0 {
				pose(n*s.app, "mirador_web_app_secondes_total", "part", "application")
				pose(n, "mirador_web_app_secondes_total", "part", "total")
				pose(n*s.erreurs*s.muette, "mirador_web_5xx_total", "origine", "muette")
				pose(n*s.erreurs*(1-s.muette), "mirador_web_5xx_total", "origine", "application")
				pose(0, "mirador_web_5xx_total", "origine", "proxy")
			}
		}
		_, _ = app.Append(0, labels.FromStrings("__name__", "mirador_web_source_info", "instance", "web1", "source", "fichier:/x", "serveur", "nginx", "format", "json", "etat", "lu", "duree", "1", "hote", "1"), ts.UnixMilli(), 1)
		if err := app.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	b.c.lecteur = alertes.NouveauLecteur(db, nil)
	for _, p := range []string{"24h", "7j", "30j"} {
		d := b.c.donneesTraficWeb(&req{r: httptest.NewRequest("GET", "/web-traffic?periode="+p, nil), t: fin})
		if len(d.Kpis) != 4 || d.Erreur != "" {
			t.Fatalf("%s : %d chiffres, %q", p, len(d.Kpis), d.Erreur)
		}
		if k := d.Kpis[1]; k.Lien != "/web-traffic/requests?codes=5xx" || k.Plus != "" { // la moitié des 5xx : on ne sait pas
			t.Errorf("%s : 5xx %q, %q", p, k.Lien, k.Plus)
		}
		if k := d.Kpis[2]; k.Plus != "application : 50 % du temps" || k.Lien != "/web-traffic/requests?lent=800" {
			t.Errorf("%s : p95 %q, %q", p, k.Plus, k.Lien)
		}
		details := map[string]string{}
		for _, x := range d.ARegarder {
			details[x.Titre+" "+x.Site] = x.Detail
		}
		for cle, veut := range map[string]string{"Erreurs du serveur appli.exemple.fr": ": l'application n'a pas répondu (", "Réponses lentes appli.exemple.fr": ", à cause de l'application (90 % du temps)",
			"Réponses lentes proxy.exemple.fr": ", pas à cause de l'application (10 % du temps)"} {
			if !strings.Contains(details[cle], veut) {
				t.Errorf("%s : %s = %q", p, cle, details[cle])
			}
		}
		if x := details["Erreurs du serveur caddy.exemple.fr"]; x == "" || strings.Contains(x, "application") {
			t.Errorf("%s : Caddy ne dit rien, lu %q", p, x)
		}
		for _, l := range d.Sites {
			if veut := map[string]string{"appli.exemple.fr": "90 %", "proxy.exemple.fr": "10 %"}[l.Site]; l.PartApp != veut || (l.Muettes != "") != (l.Site == "appli.exemple.fr") {
				t.Errorf("%s : %s : %q, %q", p, l.Site, l.PartApp, l.Muettes)
			}
		}
		if p == "30j" && d.Ecart != "" {
			t.Errorf("30 jours : comparés à %q", d.Ecart)
		}
	}
	// Erreurs gardées 24 h : le chiffre y mène. Détail coupé : pas de lien.
	b.executer(t, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('`+traficweb.Cle+`', '{"erreurs_24h":true}', 0, 'essai') ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur`)
	if _, corps, _ := b.get(cl, "/web-traffic?periode=24h&site=appli.exemple.fr"); !strings.Contains(corps, `<a class="kpi" href="/web-traffic/requests?site=appli.exemple.fr&amp;vue=24h"`) {
		t.Error("chiffre des 5xx : lien vers les erreurs gardées absent")
	}
	b.executer(t, `UPDATE reglages SET valeur = '{"sans_detail":true}' WHERE cle = '`+traficweb.Cle+`'`)
	if _, corps, _ := b.get(cl, "/web-traffic?periode=24h"); strings.Contains(corps, `<a class="kpi"`) || !strings.Contains(corps, `<div class="kpi">`) {
		t.Error("détail coupé : chiffres encore cliquables")
	}
}

// « Tout sauf », champs gardés et vue des erreurs (SPEC § 599 à 602).
func TestRequetesSauf(t *testing.T) {
	b := nouveauBanc(t)
	b.c.opt.Direct = direct.Nouveau()
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "vps")
	b.post(cl, "/settings/features", url.Values{"csrf": {b.csrf(cl, "/settings/features")}, "action": {"fonctions"}, "module_trafic_web": {"1"}})
	b.executer(t, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('`+traficweb.Cle+`', '{"erreurs_24h":true}', 0, 'essai') ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur`)
	id, _ := flotte.IDMachine(context.Background(), b.c.db, "vps")
	now := b.h.maintenant()
	l := func(site, client string, code, origine int, duree, app float64) protocole.DirectLigne {
		return protocole.DirectLigne{T: now.Add(-time.Minute).UnixMilli(), Site: site, Methode: "GET", Chemin: "/p", Code: code, Duree: duree, Client: client, Logiciel: "robot x", Origine: origine, DureeApp: app}
	}
	if err := traficweb.EnregistrerErreurs(context.Background(), b.c.db, id, []protocole.DirectLigne{l("a.exemple.fr", "203.0.113.4", 502, 3, 2, 1.95),
		l("b.exemple.fr", "203.0.113.5", 500, 1, 0.2, 0.19), l("c.exemple.fr", "203.0.113.6", 500, 0, 0.2, 0)}, 0, now); err != nil {
		t.Fatal(err)
	}
	lire := func(q string) string {
		code, corps, _ := b.get(cl, "/web-traffic/requests?"+q)
		if code != http.StatusOK {
			t.Fatalf("%s : %d", q, code)
		}
		return html.UnescapeString(corps)
	}
	corps := lire("vue=24h")
	for _, x := range []string{"rq-avec-origine", `href="/web-traffic/requests?qui=muette&vue=24h">pas de réponse</a>`, `title="dont application : 1,95 s">2,00 s</td>`, `data-q="3"`, `data-s="a.exemple.fr"`,
		`href="/web-traffic/requests?sauf_logiciel=robots&vue=24h" data-rq-lien>Sans les robots</a>`, `sauf_client=127.0.0.1&vue=24h" data-rq-lien>Sans mon adresse</a>`, "data-rq-resume"} {
		if !strings.Contains(corps, x) {
			t.Errorf("vue 24 h : %q absent", x)
		}
	}
	for q, veut := range map[string]string{"": "abc", "&qui=muette": "a", "&qui=application": "b", "&sauf_site=a.exemple.fr,b.exemple.fr": "c", "&sauf_codes=500": "a", "&sauf_client=203.0.113.": "", "&sauf_logiciel=robots": ""} {
		got, c := "", lire("vue=24h"+q)
		for _, s := range "abc" {
			if strings.Contains(c, `data-s="`+string(s)+`.exemple.fr"`) {
				got += string(s)
			}
		}
		if got != veut {
			t.Errorf("%q : %q, voulu %q", q, got, veut)
		}
	}
	corps = lire("sauf_site=a.exemple.fr,b.exemple.fr&site=c.exemple.fr&qui=proxy&sauf_pays=fr,zzz")
	for _, x := range []string{`sauf site <b>a.exemple.fr</b>`, `<input type="hidden" name="sauf_site" value="a.exemple.fr,b.exemple.fr">`, `<input type="hidden" name="qui" value="proxy">`,
		`réponse de <b>proxy seul</b>`, `href="/web-traffic/requests?qui=proxy&sauf_site=a.exemple.fr%2Cb.exemple.fr%2Cc.exemple.fr"`, // inverser « site »
		`href="/web-traffic/requests?qui=proxy&sauf_site=b.exemple.fr&site=a.exemple.fr"`} { // inverser « sauf site a »
		if !strings.Contains(corps, x) {
			t.Errorf("filtres : %q absent", x)
		}
	}
	// Recherches : gardée, remplacée, supprimée ; celle d'un autre ne se touche pas.
	csrf := b.csrf(cl, "/web-traffic/requests")
	poser := func(c *http.Client, jeton string, v url.Values) {
		v.Set("csrf", jeton)
		if code, _, _ := b.post(c, "/web-traffic/requests/searches", v); code != http.StatusSeeOther {
			t.Fatalf("recherche : %d", code)
		}
	}
	nb := func() (n int, req string) {
		_ = b.db.QueryRow(`SELECT count(*), coalesce(max(requete), '') FROM recherches_web`).Scan(&n, &req)
		return
	}
	poser(cl, csrf, url.Values{"nom": {"Essai"}, "requete": {"codes=5xx&autre=x&sauf_client=203.0.113.4"}})
	if n, r := nb(); n != 1 || r != "codes=5xx&sauf_client=203.0.113.4" {
		t.Fatalf("gardée : %d, %q", n, r)
	}
	if corps = lire(""); !strings.Contains(corps, `href="/web-traffic/requests?codes=5xx&sauf_client=203.0.113.4" data-rq-lien>Essai</a>`) {
		t.Error("recherche absente du menu")
	}
	poser(cl, csrf, url.Values{"nom": {"Essai"}, "requete": {"lent=900"}})
	for _, v := range []url.Values{{"nom": {""}, "requete": {"lent=1"}}, {"nom": {"a<b"}, "requete": {"lent=1"}}, {"nom": {"vide"}, "requete": {""}}} {
		poser(cl, csrf, v)
	}
	if n, r := nb(); n != 1 || r != "lent=900" {
		t.Errorf("remplacée : %d, %q", n, r)
	}
	lea := b.connecterLecture(t)
	if _, corps, _ := b.get(lea, "/web-traffic/requests"); strings.Contains(corps, ">Essai</a>") {
		t.Error("recherche d'un autre compte montrée")
	}
	jl := b.csrf(lea, "/web-traffic/requests")
	poser(lea, jl, url.Values{"action": {"supprimer"}, "id": {"1"}})
	if n, _ := nb(); n != 1 {
		t.Error("recherche d'un autre compte supprimée")
	}
	poser(cl, csrf, url.Values{"action": {"supprimer"}, "id": {"1"}})
	if n, _ := nb(); n != 0 {
		t.Error("recherche pas supprimée")
	}
	// Adresses masquées : « mon adresse » l'est aussi ; aucune : pas proposé.
	b.executer(t, `UPDATE reglages SET valeur = '{"adresses":"masquees"}' WHERE cle = '`+traficweb.Cle+`'`)
	if corps = lire(""); !strings.Contains(corps, `sauf_client=127.0.0.x"`) {
		t.Error("adresse du visiteur pas masquée")
	}
}
