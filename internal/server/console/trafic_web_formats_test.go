// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"mirador-stack/internal/server/flotte"
)

// Lot 4 (SPEC § 219.14) : aide « à compléter », format personnalisé par
// source, pages de métriques de repli ; envoyés aux agents.
func TestTraficWebFormatsEtRepli(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "vps", "web1")
	series := append(seriesTraficWebTest(),
		serieTest{[]string{"__name__", "mirador_web_source_info", "instance", "web1", "source", "fichier:/srv/www/acces.log", "serveur", "apache",
			"format", "", "etat", "illisible", "duree", "0", "hote", "0"}, constante(1)},
		serieTest{[]string{"__name__", "mirador_web_repli_info", "instance", "vps", "serveur", "caddy", "adresse", "http://127.0.0.1:2019/metrics",
			"etat", "lu"}, constante(1)})
	b.metriquesSimulees(t, series)
	ctx := context.Background()
	idVps, _ := flotte.IDMachine(ctx, b.c.db, "vps")
	idWeb1, _ := flotte.IDMachine(ctx, b.c.db, "web1")
	config := func(id int64) string {
		t.Helper()
		doc, _, err := flotte.ConfigMachine(ctx, b.c.db, id)
		if err != nil {
			t.Fatal(err)
		}
		return string(doc)
	}
	v := url.Values{"csrf": {b.csrf(cl, "/settings/features")}, "action": {"fonctions"}, "module_docker": {"1"}, "module_trafic_web": {"1"}}
	if code, _, _ := b.post(cl, "/settings/features", v); code != http.StatusSeeOther {
		t.Fatalf("modules : %d", code)
	}

	// Aide sous la source illisible : lignes Apache à copier.
	// Page Sources (SPEC § 219.15) : carte « À corriger » de la source.
	_, corps, _ := b.get(cl, "/web-traffic/sources")
	for _, a := range []string{"Format non reconnu. Régler le journal ainsi", "LogFormat &#34;%h %l %u %t", "Ou saisir son format (format personnalisé)",
		`action="/web-traffic/format"`, "Pages de métriques", `action="/web-traffic/fallback"`, "⚠ format non reconnu", "Corriger ↓",
		// La ligne nginx longue défile dans son cadre (bug du 14/12) : plus
		// dans une ligne du tableau.
		`<tr class="tw-plus">`} {
		if a == `<tr class="tw-plus">` {
			if strings.Contains(corps, a) {
				t.Error("aide encore dans le tableau")
			}
			continue
		}
		if !strings.Contains(corps, a) {
			t.Errorf("page : %q absent", a)
		}
	}

	// Format personnalisé : compilé à la saisie, envoyé à l'agent.
	web1 := strconv.FormatInt(idWeb1, 10)
	v = url.Values{"csrf": {b.csrf(cl, "/web-traffic")}, "machine": {web1}, "source": {"fichier:/srv/www/acces.log"},
		"format": {`"%v %h %t \"%r\" %>s %O %D"`}, "retour": {"/web-traffic/sources"}}
	if code, _, h := b.post(cl, "/web-traffic/format", v); code != http.StatusSeeOther || h.Get("Location") != "/web-traffic/sources" {
		t.Fatalf("format : %d %s", code, h.Get("Location"))
	}
	if c := config(idWeb1); !strings.Contains(c, `"trafic_web_formats":{"fichier:/srv/www/acces.log":"\"%v %h %t \\\"%r\\\" %\u003es %O %D\""}`) {
		t.Errorf("agent : %s", c)
	}
	if _, corps, _ = b.get(cl, "/web-traffic/sources"); !strings.Contains(corps, `>saisi</span>`) {
		t.Error("format saisi : pastille absente")
	}
	// Format sans code de réponse : refusé, rien changé.
	v.Set("format", "$remote_addr $request")
	b.post(cl, "/web-traffic/format", v)
	if _, corps, _ = b.get(cl, "/web-traffic/sources"); !strings.Contains(corps, "Format refusé : le code de réponse manque") {
		t.Error("format sans code : pas de message")
	}
	if strings.Contains(config(idWeb1), "$remote_addr $request") {
		t.Error("format invalide enregistré")
	}
	// Vide : retiré.
	v.Set("format", "")
	b.post(cl, "/web-traffic/format", v)
	if strings.Contains(config(idWeb1), "trafic_web_formats") {
		t.Error("format vide : pas retiré")
	}

	// Page de métriques : ajoutée, état montré ; adresse publique refusée.
	vps := strconv.FormatInt(idVps, 10)
	v = url.Values{"csrf": {b.csrf(cl, "/web-traffic")}, "machine": {vps}, "serveur": {"caddy"}, "adresse": {"http://127.0.0.1:2019/metrics"}}
	if code, _, _ := b.post(cl, "/web-traffic/fallback", v); code != http.StatusSeeOther {
		t.Fatalf("repli : %d", code)
	}
	if c := config(idVps); !strings.Contains(c, `"trafic_web_repli":[{"serveur":"caddy","adresse":"http://127.0.0.1:2019/metrics"}]`) {
		t.Errorf("agent : %s", c)
	}
	if _, corps, _ = b.get(cl, "/web-traffic/sources"); !strings.Contains(corps, "lue : trafic compté depuis les métriques") {
		t.Error("état de la page de métriques absent")
	}
	for _, mauvaise := range []string{"http://203.0.113.9/metrics", "http://caddy.lan:2019/metrics", "file:///etc/passwd", "https://127.0.0.1/"} {
		v.Set("adresse", mauvaise)
		b.post(cl, "/web-traffic/fallback", v)
		if strings.Contains(config(idVps), mauvaise) {
			t.Errorf("adresse acceptée : %s", mauvaise)
		}
	}
	v.Set("adresse", "http://127.0.0.1:2019/metrics")
	v.Set("serveur", "apache")
	b.post(cl, "/web-traffic/fallback", v)
	if strings.Contains(config(idVps), "apache") {
		t.Error("serveur inconnu accepté")
	}
	// Retirer.
	v = url.Values{"csrf": {b.csrf(cl, "/web-traffic")}, "machine": {vps}, "adresse": {"http://127.0.0.1:2019/metrics"}, "retirer": {"1"}}
	b.post(cl, "/web-traffic/fallback", v)
	if strings.Contains(config(idVps), "trafic_web_repli") {
		t.Error("page de métriques non retirée")
	}
}
