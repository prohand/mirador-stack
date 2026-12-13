// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"mirador-stack/internal/server/flotte"
)

// seriesTraficWebTest : un site derrière Traefik (vps), un fichier nginx
// sans droit de lecture (web1).
func seriesTraficWebTest() []serieTest {
	s := func(nom, inst string, v ...string) []string {
		return append([]string{"__name__", nom, "instance", inst}, v...)
	}
	req := func(classe string, n float64) serieTest {
		return serieTest{s("mirador_web_requetes_total", "vps", "site", "cloud.exemple.fr", "serveur", "traefik", "classe", classe),
			func(k int) float64 { return float64(k) * n }}
	}
	seau := func(le string, n float64) serieTest {
		return serieTest{s("mirador_web_duree_secondes_bucket", "vps", "site", "cloud.exemple.fr", "serveur", "traefik", "le", le),
			func(k int) float64 { return float64(k) * n }}
	}
	return []serieTest{
		req("2xx", 90), req("3xx", 0), req("4xx", 6), req("5xx", 8),
		seau("0.05", 50), seau("0.1", 80), seau("0.5", 95), seau("1", 99), seau("+Inf", 100),
		{s("mirador_web_octets_total", "vps", "site", "cloud.exemple.fr", "serveur", "traefik", "sens", "envoye"), func(k int) float64 { return float64(k) * 1e6 }},
		{s("mirador_web_octets_total", "vps", "site", "cloud.exemple.fr", "serveur", "traefik", "sens", "recu"), func(k int) float64 { return float64(k) * 1e4 }},
		{s("mirador_web_source_info", "vps", "source", "docker:traefik", "serveur", "traefik", "format", "json", "etat", "lu", "duree", "1", "hote", "1"), constante(1)},
		{s("mirador_web_source_lignes_total", "vps", "source", "docker:traefik", "resultat", "reconnues"), func(k int) float64 { return float64(k) * 100 }},
		{s("node_systemd_unit_state", "web1", "name", "nginx.service", "state", "active"), constante(1)},
		{s("mirador_web_source_info", "web1", "source", "fichier:/var/log/nginx/access.log", "serveur", "nginx", "format", "", "etat", "droits", "duree", "0", "hote", "0"), constante(1)},
	}
}

// Module « à activer » (SPEC § 219.8) : décoché par défaut (page 404,
// menu, rien envoyé aux agents) ; coché : page, configuration des agents ;
// source décochée, machine exclue ; décoché de nouveau : tout s'arrête.
func TestTraficWeb(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "vps", "web1")
	b.metriquesSimulees(t, seriesTraficWebTest())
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
	modules := func(web bool) {
		t.Helper()
		v := url.Values{"csrf": {b.csrf(cl, "/settings/interface")}, "module_docker": {"1"}, "module_schema": {"1"}}
		if web {
			v.Set("module_trafic_web", "1")
		}
		if code, _, _ := b.post(cl, "/settings/interface/modules", v); code != http.StatusSeeOther {
			t.Fatalf("modules : %d", code)
		}
	}

	// Défaut : désactivé, même avec une liste de modules déjà enregistrée
	// (mise à jour d'une installation existante).
	modules(false)
	code, corps, _ := b.get(cl, "/web-traffic")
	if code != http.StatusNotFound || !strings.Contains(corps, "Le trafic web est désactivé") || strings.Contains(corps, `href="/web-traffic"`) {
		t.Fatalf("désactivé par défaut : %d", code)
	}
	if strings.Contains(config(idVps), "trafic_web") {
		t.Fatal("agent : trafic_web envoyé, module décoché")
	}
	if _, corps, _ = b.get(cl, "/settings/interface"); strings.Contains(corps, `name="module_trafic_web" value="1" checked`) {
		t.Error("case du module cochée par défaut")
	}

	// Seule aide tant qu'il est décoché : la page Applications.
	if _, corps, _ = b.get(cl, "/applications"); !strings.Contains(corps, "Serveur web détecté sur 1 machine") {
		t.Error("Applications : aide « Serveur web détecté » absente")
	}

	modules(true)
	if _, corps, _ = b.get(cl, "/applications"); strings.Contains(corps, "Serveur web détecté") {
		t.Error("Applications : aide montrée, module coché")
	}
	code, corps, _ = b.get(cl, "/web-traffic?periode=1h")
	if code != http.StatusOK {
		t.Fatalf("page : %d", code)
	}
	for _, a := range []string{`href="/web-traffic"`, "cloud.exemple.fr", "Traefik · vps", `<svg class="tw-courbe"`, `class="tw-courbe tw-latence"`,
		"Sources trouvées", "conteneur traefik (sortie)", "pas le droit de lire", "/var/log/nginx/access.log", "Effacer les données du trafic web",
		"5xx 7,7 %", "Erreurs serveur (5xx)"} {
		if !strings.Contains(corps, a) {
			t.Errorf("page : %q absent", a)
		}
	}
	if c := config(idVps); !strings.Contains(c, `"trafic_web":true`) || strings.Contains(c, "trafic_web_ignorer") {
		t.Errorf("agent : %s", c)
	}

	// Filtre sur une machine sans requête : page vide, sans erreur.
	if code, corps, _ = b.get(cl, "/web-traffic?machine=web1"); code != http.StatusOK || !strings.Contains(corps, "Aucune requête reçue") {
		t.Errorf("filtre machine : %d", code)
	}
	// Valeur de filtre avec des guillemets : échappée, pas d'erreur.
	if code, corps, _ = b.get(cl, `/web-traffic?site=%22%7D+or+vector(1)+%23`); code != http.StatusOK || strings.Contains(corps, "message erreur") {
		t.Errorf("filtre échappé : %d", code)
	}

	// Source décochée : envoyée à l'agent, montrée « non suivie ».
	v := url.Values{"csrf": {b.csrf(cl, "/web-traffic")}, "machine": {strconv.FormatInt(idWeb1, 10)},
		"source": {"fichier:/var/log/nginx/access.log"}, "suivi": {"0"}, "retour": {"/web-traffic?periode=24h"}}
	if code, _, h := b.post(cl, "/web-traffic/source", v); code != http.StatusSeeOther || h.Get("Location") != "/web-traffic?periode=24h#sources" {
		t.Fatalf("source : %d %s", code, h.Get("Location"))
	}
	if c := config(idWeb1); !strings.Contains(c, `"trafic_web_ignorer":["fichier:/var/log/nginx/access.log"]`) {
		t.Errorf("agent après source décochée : %s", c)
	}
	if _, corps, _ = b.get(cl, "/web-traffic"); !strings.Contains(corps, "non suivie") {
		t.Error("source décochée : « non suivie » absent")
	}
	// Source invalide : refusée.
	v.Set("source", "fichier:../etc/shadow")
	b.post(cl, "/web-traffic/source", v)
	if strings.Contains(config(idWeb1), "shadow") {
		t.Error("source invalide enregistrée")
	}

	// Machine exclue : son agent ne lit plus rien ; l'autre continue.
	v = url.Values{"csrf": {b.csrf(cl, "/web-traffic")}, "machine": {strconv.FormatInt(idVps, 10)}, "exclure": {"1"}}
	if code, _, _ := b.post(cl, "/web-traffic/machine", v); code != http.StatusSeeOther {
		t.Fatalf("exclure : %d", code)
	}
	if strings.Contains(config(idVps), "trafic_web") || !strings.Contains(config(idWeb1), `"trafic_web":true`) {
		t.Error("machine exclue : configuration des agents")
	}
	if _, corps, _ = b.get(cl, "/web-traffic"); !strings.Contains(corps, "exclue : rien n&#39;est lu") && !strings.Contains(corps, "exclue : rien n'est lu") {
		t.Error("machine exclue : pastille absente")
	}

	// Page de la machine : bloc « Trafic web », retour vers elle.
	if _, corps, _ = b.get(cl, "/machines/web1"); !strings.Contains(corps, `id="trafic-web"`) || !strings.Contains(corps, "Ne rien lire sur cette machine") {
		t.Error("page machine : bloc Trafic web absent")
	}
	v = url.Values{"csrf": {b.csrf(cl, "/machines/web1")}, "machine": {strconv.FormatInt(idWeb1, 10)}, "exclure": {"1"}, "retour": {"/machines/web1"}}
	if _, _, h := b.post(cl, "/web-traffic/machine", v); h.Get("Location") != "/machines/web1" {
		t.Errorf("exclure depuis la page machine : %s", h.Get("Location"))
	}
	if strings.Contains(config(idWeb1), "trafic_web") {
		t.Error("web1 exclue : trafic_web encore envoyé")
	}

	// Effacer sans la case de confirmation : refusé.
	v = url.Values{"csrf": {b.csrf(cl, "/web-traffic")}}
	if _, _, h := b.post(cl, "/web-traffic/erase", v); h.Get("Location") != "/web-traffic" {
		t.Errorf("effacer : %s", h.Get("Location"))
	}
	if _, corps, _ = b.get(cl, "/web-traffic"); !strings.Contains(strings.ToLower(corps), "cocher la case de confirmation") {
		t.Error("effacer sans confirmation : pas de message")
	}

	// Module décoché : tout s'arrête.
	modules(false)
	if code, _, _ = b.get(cl, "/web-traffic"); code != http.StatusNotFound || strings.Contains(config(idWeb1), "trafic_web") {
		t.Errorf("module décoché : %d", code)
	}
}

// quantileSeaux : mêmes valeurs que histogram_quantile de Prometheus.
func TestQuantileSeaux(t *testing.T) {
	b := nouveauBanc(t)
	b.metriquesSimulees(t, seriesTraficWebTest())
	m := b.h.maintenant()
	for _, q := range []string{"0.5", "0.9", "0.95", "0.99"} {
		es, err := b.c.lecteur.Instant(context.Background(), `histogram_quantile(`+q+`, sum by (le) (increase(mirador_web_duree_secondes_bucket[1h])))`, m)
		if err != nil || len(es) != 1 {
			t.Fatal(err)
		}
		sx, _ := b.c.lecteur.Instant(context.Background(), `sum by (le) (increase(mirador_web_duree_secondes_bucket[1h]))`, m)
		seaux := map[float64]float64{}
		for _, e := range sx {
			le, _ := strconv.ParseFloat(e.Etiquettes.Get("le"), 64)
			seaux[le] = e.Valeur
		}
		f, _ := strconv.ParseFloat(q, 64)
		if g := quantileSeaux(f, seaux); math.Abs(g-es[0].Valeur) > 1e-9 {
			t.Errorf("q=%s : %g, Prometheus %g", q, g, es[0].Valeur)
		}
	}
	inf := math.Inf(1)
	for _, c := range []struct {
		s    map[float64]float64
		q, v float64
	}{
		{map[float64]float64{0.1: 0, 0.5: 0, inf: 0}, 0.5, math.NaN()}, // aucune requête
		{map[float64]float64{0.1: 10, inf: 10}, 0.95, 0.095},           // premier seau : depuis 0
		{map[float64]float64{0.1: 0, 1: 0, inf: 10}, 0.5, 1},           // au-delà du dernier seau : sa borne
		{map[float64]float64{0.1: 5}, 0.5, math.NaN()},                 // sans +Inf
	} {
		g := quantileSeaux(c.q, c.s)
		if !(g == c.v || math.IsNaN(g) && math.IsNaN(c.v) || math.Abs(g-c.v) < 1e-9) {
			t.Errorf("%v q=%g : %g, attendu %g", c.s, c.q, g, c.v)
		}
	}
}
