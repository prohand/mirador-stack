// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bufio"
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/direct"
	"mirador-stack/internal/server/flotte"
)

// Trafic web › Requêtes (SPEC § 219.16).

// Comptes d'une seconde selon l'agent : filtre appliqué par l'agent
// (exact), toutes les lignes (exact), échantillon (estimation).
func TestLecteurRQ(t *testing.T) {
	f := protocole.FiltreDirect{Code: "err"}
	x := &lecteurRQ{f: f, texte: f.Texte()}
	ok := protocole.DirectLigne{T: 2, Site: "a", Code: 200, Duree: 0.1}
	ko := protocole.DirectLigne{T: 1, Site: "a", Code: 502, Duree: 0.1, Client: "198.51.100.7"}
	var s secondeRQ
	// Agent à jour, même filtre : 40 retenues, 2 lignes montrées.
	x.ajouter(&s, "vps", &protocole.DirectWeb{Vues: 100, Requetes: true, Filtre: "codes=err", Retenues: 40, Lignes: []protocole.DirectLigne{ko, ko}})
	if s.N != 40 || !s.Ech || s.Approx || len(s.Lignes) != 2 || s.Lignes[0].Machine != "vps" {
		t.Fatalf("filtre de l'agent : %+v", s)
	}
	// Ancien agent, toutes les lignes : compte exact.
	s = secondeRQ{}
	x.ajouter(&s, "web1", &protocole.DirectWeb{Vues: 2, Lignes: []protocole.DirectLigne{ok, ko}})
	if s.N != 1 || s.Ech || s.Approx || len(s.Lignes) != 1 {
		t.Fatalf("toutes les lignes : %+v", s)
	}
	// Échantillon (ancien agent, ou filtre d'une autre page) : estimation.
	s = secondeRQ{}
	x.ajouter(&s, "web1", &protocole.DirectWeb{Vues: 1000, Lignes: []protocole.DirectLigne{ok, ko, ok, ok}})
	x.ajouter(&s, "vps", &protocole.DirectWeb{Vues: 10, Requetes: true, Filtre: "", Retenues: 10, Lignes: []protocole.DirectLigne{ok, ko}})
	x.finir(&s)
	if s.N != 250+5 || !s.Ech || !s.Approx || len(s.Lignes) != 2 || s.Vues != 1010 {
		t.Fatalf("échantillon : %+v", s)
	}
	// Filtre trop long pour les agents : ils en ont appliqué une partie, le
	// compte vient des lignes que le serveur garde.
	s = secondeRQ{}
	(&lecteurRQ{f: f, texte: "site=a", partiel: true}).ajouter(&s, "vps", &protocole.DirectWeb{Vues: 9, Requetes: true, Filtre: "site=a", Retenues: 2, Lignes: []protocole.DirectLigne{ok, ko}})
	if s.N != 1 || s.Ech || s.Approx || len(s.Lignes) != 1 {
		t.Fatalf("filtre partiel : %+v", s)
	}
	// Bornes d'un message : 400 lignes, réparties, dans l'ordre.
	s = secondeRQ{}
	for i := 0; i < 1000; i++ {
		s.Lignes = append(s.Lignes, ligneFluxTW{T: int64(i)})
	}
	x.finir(&s)
	if len(s.Lignes) != lignesMsgRQ || !s.Ech || s.Lignes[0].T != 0 || s.Lignes[len(s.Lignes)-1].T < 990 {
		t.Fatalf("bornes : %d lignes, %v", len(s.Lignes), s.Ech)
	}
	// Liens des filtres : un ajouté, un retiré, le reste gardé.
	if l := (etatRQ{machine: "vps", f: f}).lien("site", "a b"); l != "/web-traffic/requests?codes=err&machine=vps&site=a+b" {
		t.Errorf("lien : %s", l)
	}
	if l := (etatRQ{f: f}).lien("codes", ""); l != "/web-traffic/requests" {
		t.Errorf("lien sans filtre : %s", l)
	}
	// Pays et vue 24 h gardés dans les liens (SPEC § 219.17).
	if l := (etatRQ{pays: "FR", vue24h: true, f: f}).lien("codes", ""); l != "/web-traffic/requests?pays=FR&vue=24h" {
		t.Errorf("lien pays : %s", l)
	}
}

// De bout en bout : page, filtres, flux (filtre envoyé aux agents,
// lignes filtrées, comptes), réglage du détail coupé, anglais.
func TestTraficWebRequetes(t *testing.T) {
	ancienV, ancienR := verifFlux, rythmeDirectTW
	verifFlux, rythmeDirectTW = 0, 50*time.Millisecond
	t.Cleanup(func() { verifFlux, rythmeDirectTW = ancienV, ancienR })
	b := nouveauBanc(t)
	hub := direct.Nouveau()
	b.c.opt.Direct = hub
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "vps", "web1")
	b.metriquesSimulees(t, seriesTraficWebTest())
	for _, q := range []string{
		`UPDATE machines SET version_agent = '0.8.0', capacites = 'surveillance,direct,web' WHERE nom = 'vps'`,
		`UPDATE machines SET version_agent = '0.7.0', capacites = 'surveillance,direct' WHERE nom = 'web1'`,
	} {
		if _, err := b.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	idVps, _ := flotte.IDMachine(ctx, b.c.db, "vps")
	// Module décoché : ni page ni flux.
	for _, p := range []string{"/web-traffic/requests", "/web-traffic/requests/live"} {
		if code, _, _ := b.get(cl, p); code != http.StatusNotFound {
			t.Fatalf("module décoché : %s %d", p, code)
		}
	}
	v := url.Values{"csrf": {b.csrf(cl, "/settings/features")}, "action": {"fonctions"}, "module_trafic_web": {"1"}}
	if code, _, _ := b.post(cl, "/settings/features", v); code != http.StatusSeeOther {
		t.Fatalf("modules : %d", code)
	}

	// Page sans filtre.
	code, corps, _ := b.get(cl, "/web-traffic/requests")
	if code != http.StatusOK {
		t.Fatalf("page : %d", code)
	}
	for _, a := range []string{`class="actif" aria-current="page" href="/web-traffic/requests">Requêtes HTTP</a>`, `data-rq="/web-traffic/requests/live"`,
		"Pas de direct (agent à mettre à jour) : web1", `name="chemin"`, `name="client"`, `name="lent"`, "Exporter (CSV)", "Vider l'écran",
		`data-rq-client`, `<option value="robots">robots</option>`} {
		if !strings.Contains(corps, a) {
			t.Errorf("page : %q absent", a)
		}
	}
	if strings.Contains(corps, "Filtres :") || strings.Contains(corps, "Tout effacer") {
		t.Error("page sans filtre : puces montrées")
	}
	// L'onglet est aussi sur les pages Trafic et Sources.
	for _, p := range []string{"/web-traffic", "/web-traffic/sources"} {
		if _, c, _ := b.get(cl, p); !strings.Contains(c, `href="/web-traffic/requests">Requêtes HTTP</a>`) {
			t.Errorf("%s : onglet Requêtes absent", p)
		}
	}
	// Filtres dans l'adresse : flux, puces, valeurs gardées ; valeur
	// impossible ignorée ; texte échappé.
	_, corps, _ = b.get(cl, "/web-traffic/requests?codes=err&client=198.51.100.&lent=abc&chemin=%3Cb%3E&machine=inconnue")
	for _, a := range []string{`data-rq="/web-traffic/requests/live?chemin=%3Cb%3E&amp;client=198.51.100.&amp;codes=err"`,
		`codes <b>erreurs (4xx, 5xx)</b>`, `client <b>198.51.100.</b>`, `chemin <b>&lt;b&gt;</b>`,
		`href="/web-traffic/requests?chemin=%3Cb%3E&amp;codes=err"`, `value="198.51.100."`, `class="actif" aria-current="true">Erreurs</a>`,
		`data-rq-filtre="1"`, "Tout effacer"} {
		if !strings.Contains(corps, a) {
			t.Errorf("page filtrée : %q absent", a)
		}
	}
	if strings.Contains(corps, "<b><b>") || strings.Contains(corps, `name="lent" min="1" max="3600000" value="abc"`) {
		t.Error("page filtrée : valeur non échappée ou impossible gardée")
	}
	// Code exact (clic sur un code) : montré dans les choix.
	if _, corps, _ = b.get(cl, "/web-traffic/requests?codes=404"); !strings.Contains(corps, `class="actif" aria-current="true">404</a>`) {
		t.Error("code exact absent des choix")
	}

	// Flux : filtre envoyé à l'agent de vps seulement.
	if code, _, _ := b.get(b.client(), "/web-traffic/requests/live"); code == http.StatusOK {
		t.Fatal("flux sans connexion")
	}
	if code, _, _ := b.get(cl, "/web-traffic/requests/live?machine=web1"); code != http.StatusConflict {
		t.Errorf("agent trop ancien : %d (409 attendu)", code)
	}
	m := b.h.maintenant().UnixMilli()
	ko := protocole.DirectLigne{T: m - 2000, Site: "a.example.org", Methode: "GET", Chemin: "/<script>", Code: 404, Duree: 0.002, Octets: 5, Client: "198.51.100.7", Logiciel: "robot zgrab"}
	hub.AbonnerWeb([]int64{idVps}) // relevé d'avant l'ouverture (page Trafic) : montré au début
	hub.Recevoir(idVps, protocole.Direct{T: m - 2000, Reseau: true, Web: webTest("a.example.org", "traefik", 4, 1, 0, ko,
		protocole.DirectLigne{T: m - 2000, Site: "a.example.org", Code: 200, Duree: 0.1})})
	resp, err := cl.Get(b.srv.URL + "/web-traffic/requests/live?codes=err")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("flux : %v %v", err, resp)
	}
	defer resp.Body.Close()
	lu := bufio.NewReader(resp.Body)
	e := lireEvenement(t, lu)
	if !strings.HasPrefix(e, `debut {"machines":["vps"],"max":900,`) || strings.Count(e, `"c":404`) != 1 || strings.Contains(e, `"c":200`) {
		t.Fatalf("début : %s", e)
	}
	if hub.Mode(idVps) != "web,requetes" || hub.Filtre(idVps) != "codes=err" {
		t.Fatalf("agent : mode %q, filtre %q", hub.Mode(idVps), hub.Filtre(idVps))
	}
	// Agent à jour : lignes déjà filtrées, compte exact.
	w := webTest("a.example.org", "traefik", 90, 6, 4, ko, ko)
	w.Requetes, w.Filtre, w.Retenues = true, "codes=err", 10
	hub.Recevoir(idVps, protocole.Direct{T: m, Reseau: true, Web: w})
	e = lireEvenement(t, lu)
	var p secondeRQ
	if err := json.Unmarshal([]byte(strings.TrimPrefix(e, "point ")), &p); err != nil || !strings.HasPrefix(e, "point ") {
		t.Fatalf("point : %s", e)
	}
	if p.Vues != 100 || p.N != 10 || !p.Ech || p.Approx || len(p.Lignes) != 2 || p.Lignes[0].Chemin != "/<script>" || p.Lignes[0].Machine != "vps" {
		t.Errorf("point : %s", e)
	}
	// Texte venu des journaux : jamais rendu par le serveur (échappé en JSON,
	// posé avec textContent par la page).
	if strings.Contains(e, "<script>") {
		t.Error("chemin non échappé dans le flux")
	}
	resp.Body.Close()
	for i := 0; i < 100 && hub.NbAbonnes() != 1; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if hub.NbAbonnes() != 1 || hub.Filtre(idVps) != "" || strings.Contains(hub.Mode(idVps), "requetes") {
		t.Fatalf("page fermée : %d pages, mode %q", hub.NbAbonnes(), hub.Mode(idVps))
	}

	// Détail coupé (réglage) : la page le dit, pas de flux.
	v = url.Values{"csrf": {b.csrf(cl, "/settings/web-traffic")}, "adresses": {"aucune"}, "retour": {"/settings/web-traffic"}}
	if code, _, _ := b.post(cl, "/web-traffic/detail", v); code != http.StatusSeeOther {
		t.Fatalf("réglage : %d", code)
	}
	_, corps, _ = b.get(cl, "/web-traffic/requests")
	if !strings.Contains(corps, "Chemins, adresses et requêtes coupés") || strings.Contains(corps, "data-rq=") {
		t.Error("détail coupé : page")
	}
	if code, _, _ := b.get(cl, "/web-traffic/requests/live"); code != http.StatusConflict {
		t.Errorf("détail coupé : flux %d", code)
	}
	// Adresses non gardées : ni colonne ni filtre Client.
	v.Set("detail", "1")
	b.post(cl, "/web-traffic/detail", v)
	_, corps, _ = b.get(cl, "/web-traffic/requests")
	if !strings.Contains(corps, "data-rq=") || strings.Contains(corps, `name="client"`) || strings.Contains(corps, "data-rq-client") {
		t.Error("sans adresses : filtre ou colonne Client montrés")
	}

	// Anglais.
	b.post(cl, "/account/language", url.Values{"csrf": {b.csrf(cl, "/account")}, "langue": {"en"}, "retour": {"/web-traffic"}})
	_, en, _ := b.get(cl, "/web-traffic/requests?codes=err")
	for _, a := range []string{">HTTP requests</a>", "Path contains", "Slower than (ms)", "Export (CSV)", "codes <b>errors (4xx, 5xx)</b>"} {
		if !strings.Contains(en, a) {
			t.Errorf("anglais : %q absent", a)
		}
	}
	for _, x := range []string{"Chemin contient", "Vider", "Plus lent", "Filtres :"} {
		if strings.Contains(html.UnescapeString(en), x) {
			t.Errorf("anglais : %q encore en français", x)
		}
	}
}

// Coût d'une seconde de flux de la page Requêtes, pire cas : 20 machines,
// relevés de 200 lignes.
func BenchmarkSecondeRQ(b *testing.B) {
	h := direct.Nouveau()
	var l []suivieTW
	var ids []int64
	for i := 1; i <= direct.MaxMachinesReseau; i++ {
		l = append(l, suivieTW{"m" + strconv.Itoa(i), int64(i)})
		ids = append(ids, int64(i))
	}
	h.AbonnerRequetes(ids, "")
	x := &lecteurRQ{k: cumulTW{pays: func(string) string { return "" }}}
	dernier := make([]int64, len(l))
	t := time.Unix(1_800_000_000, 0)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		t = t.Add(time.Second)
		for _, s := range l {
			h.Recevoir(s.id, protocole.Direct{T: t.UnixMilli(), Web: releveWebLignes(t.UnixMilli(), protocole.DirectRequetesLignes)})
		}
		s, _ := secondeRQTW(x, h, l, dernier, t)
		j, err := json.Marshal(s)
		if err != nil {
			b.Fatal(err)
		}
		b.ReportMetric(float64(len(j)), "octets/message")
	}
}

// Mémoire du hub, page Requêtes ouverte, pire cas : 20 machines × 60
// relevés, les 10 derniers avec 200 lignes.
func TestMesureHubRequetesTW(t *testing.T) {
	if testing.Short() {
		t.Skip("mesure")
	}
	var avant, apres runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&avant)
	h := direct.Nouveau()
	var ids []int64
	for i := 1; i <= direct.MaxMachinesReseau; i++ {
		ids = append(ids, int64(i))
	}
	h.AbonnerRequetes(ids, "")
	for s := int64(0); s < direct.GardesWeb; s++ {
		for _, id := range ids {
			h.Recevoir(id, protocole.Direct{T: s * 1000, Web: releveWebLignes(s*1000, protocole.DirectRequetesLignes)})
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&apres)
	t.Logf("hub, page Requêtes : %.1f Mo", float64(apres.HeapAlloc-avant.HeapAlloc)/1e6)
	runtime.KeepAlive(h)
}
