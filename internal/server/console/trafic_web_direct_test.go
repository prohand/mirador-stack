// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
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
	"mirador-stack/internal/server/geoip"
)

// Trafic web « En direct » (SPEC § 219, lot 2).

// webTest : relevé web d'une seconde d'une machine.
func webTest(site, serveur string, ok, e4, e5 int, lignes ...protocole.DirectLigne) *protocole.DirectWeb {
	s := protocole.DirectWebSite{Site: site, Serveur: serveur, Envoye: 1000}
	s.Classes[0], s.Classes[2], s.Classes[3] = ok, e4, e5
	s.Seaux[2] = ok + e4 + e5 // toutes entre 25 et 50 ms
	return &protocole.DirectWeb{Vues: ok + e4 + e5, Sites: []protocole.DirectWebSite{s}, Lignes: lignes,
		Clients:   []protocole.DirectCompte{{Nom: "198.51.100.7", N: e4, E4xx: e4}, {Nom: "192.0.2.10", N: ok, E4xx: 0}},
		Logiciels: []protocole.DirectCompte{{Nom: "Firefox", N: ok}}}
}

// Cumul d'une seconde : totaux, quantiles, sites de plusieurs machines,
// classements sur 10 s (client « rien que des 4xx » marqué), filtres,
// relevés trop vieux écartés.
func TestSecondeTW(t *testing.T) {
	h := direct.Nouveau()
	h.AbonnerWeb([]int64{1, 2})
	maintenant := time.Unix(1_800_000_000, 0)
	m := maintenant.UnixMilli()
	l := []suivieTW{{"vps", 1}, {"web1", 2}}
	ligne := protocole.DirectLigne{T: m - 300, Site: "a.example.org", Methode: "GET", Chemin: "/.env", Code: 404, Duree: 0.001, Octets: 10, Client: "198.51.100.7"}
	h.Recevoir(1, protocole.Direct{T: m - 10_000, Web: webTest("vieux.example.org", "nginx", 100, 0, 0)}) // trop vieux
	h.Recevoir(1, protocole.Direct{T: m - 200, Web: webTest("a.example.org", "traefik", 6, 3, 1, ligne)})
	h.Recevoir(2, protocole.Direct{T: m - 100, Web: webTest("b.example.org", "nginx", 10, 0, 0)})
	k := &cumulTW{pays: func(c string) string {
		if c == "198.51.100.7" {
			return "🇳🇱"
		}
		return ""
	}}
	dernier := make([]int64, 2)
	p, recu := secondeTW(k, h, l, dernier, maintenant)
	if !recu || p.N != 20 || p.C[0] != 16 || p.C[2] != 3 || p.C[3] != 1 || p.Env != 2000 {
		t.Fatalf("totaux : %+v", p)
	}
	if p.P50 <= 0.025 || p.P50 > 0.05 || p.P95 <= 0.025 || p.P95 > 0.05 {
		t.Errorf("quantiles : %v %v", p.P50, p.P95)
	}
	if len(p.Sites) != 2 || p.Sites[0].Site != "a.example.org" || p.Sites[0].E5 != 1 || p.Sites[1].Machine != "web1" { // à égalité : par nom
		t.Errorf("sites : %+v", p.Sites)
	}
	// Seaux de durée par site (p95 par site, SPEC § 219.17) : même total
	// que ses requêtes mesurées.
	for _, x := range p.Sites {
		n := 0
		for _, v := range x.Sx {
			n += v
		}
		if n == 0 || n > x.N {
			t.Errorf("seaux du site %s : %v (%d requêtes)", x.Site, x.Sx, x.N)
		}
	}
	r := p.Rangs
	if r == nil || len(r.Clients) != 2 || r.Clients[0].Nom != "192.0.2.10" || r.Clients[0].N != 16 || r.Clients[0].Q4 ||
		!r.Clients[1].Q4 || r.Clients[1].Pays != "🇳🇱" || r.Logiciels[0].N != 16 {
		t.Errorf("classements : %+v", r)
	}
	// Carte du monde (SPEC § 242) : pays des clients de la seconde (le
	// client 198.51.100.7, 3 requêtes, aux Pays-Bas ; l'autre sans pays).
	if len(p.Pays) != 1 || p.Pays["NL"] != 3 {
		t.Errorf("pays de la seconde : %v", p.Pays)
	}
	// Seconde suivante sans relevé neuf : rien de reçu ; les classements
	// gardent les 10 dernières secondes.
	p, recu = secondeTW(k, h, l, dernier, maintenant.Add(time.Second))
	if recu || p.N != 0 || p.P95 != -1 || len(p.Rangs.Clients) != 2 {
		t.Errorf("seconde vide : %v %+v", recu, p)
	}
	for i := 0; i < fenetreRangsTW; i++ {
		p, _ = secondeTW(k, h, l, dernier, maintenant.Add(time.Duration(2+i)*time.Second))
	}
	if len(p.Rangs.Clients) != 0 {
		t.Errorf("classements après 10 s : %+v", p.Rangs.Clients)
	}

	// Filtre Site : les sites suivent, pas les classements.
	k = &cumulTW{f: filtreFluxTW{site: "b.example.org"}}
	pts := histoTW(k, h, l, make([]int64, 2), maintenant)
	n := 0
	for _, x := range pts {
		n += x.N
		for _, s := range x.Sites {
			if s.Site != "b.example.org" {
				t.Errorf("site filtré : %+v", s)
			}
		}
	}
	if n != 10 {
		t.Errorf("filtre site : %d requêtes", n)
	}
	// Filtre Serveur : ses sites seulement.
	k = &cumulTW{f: filtreFluxTW{serveur: "traefik"}}
	n = 0
	for _, x := range histoTW(k, h, l, make([]int64, 2), maintenant) {
		n += x.N
	}
	if n != 10 {
		t.Errorf("filtre serveur : %d requêtes", n)
	}
}

func TestQuantilesTW(t *testing.T) {
	type attendu struct {
		p50, p95 float64
		x50, x95 bool
	}
	for nom, c := range map[string]struct {
		s []protocole.DirectWebSite
		a attendu
	}{
		"sans durée":      {nil, attendu{-1, -1, false, false}},
		"premier seau":    {[]protocole.DirectWebSite{{Seaux: [9]int{0: 100}}}, attendu{0.005, 0.0095, false, false}},
		"ancien agent":    {[]protocole.DirectWebSite{{Seaux: [9]int{8: 100}}}, attendu{2.5, 2.5, true, true}},
		"détail":          {[]protocole.DirectWebSite{{Seaux: [9]int{8: 100}, Longs: []int{100, 0, 0}}}, attendu{3.75, 4.875, false, false}},
		"plus de 30 s":    {[]protocole.DirectWebSite{{Seaux: [9]int{8: 100}, Longs: []int{0, 60, 0}}}, attendu{9.1667, 30, false, true}},
		"un sur les deux": {[]protocole.DirectWebSite{{Seaux: [9]int{8: 50}, Longs: []int{50, 0, 0}}, {Seaux: [9]int{8: 50}}}, attendu{2.5, 2.5, true, true}},
	} {
		var s seauxFluxTW
		for i := range c.s {
			s.ajouter(&c.s[i])
		}
		var g attendu
		if g.p50, g.p95, g.x50, g.x95 = quantilesTW(s); g != c.a {
			t.Errorf("%s : %+v, attendu %+v", nom, g, c.a)
		}
	}
}

func TestSelectionDirectTW(t *testing.T) {
	ms := []flotte.InfoMachine{
		{ID: 1, Nom: "vps", Statut: "approuvee", Type: "agent", Version: "1", Capacites: "surveillance,direct,web"},
		{ID: 2, Nom: "web1", Statut: "approuvee", Type: "agent", Version: "1", Capacites: "surveillance,direct"},
		{ID: 3, Nom: "exclue", Statut: "approuvee", Type: "agent", Version: "1", Capacites: "direct,web"},
		{ID: 4, Nom: "sans-source", Statut: "approuvee", Type: "agent", Version: "1", Capacites: "direct,web"},
		{ID: 5, Nom: "attente", Statut: "en_attente", Type: "agent", Version: "1", Capacites: "direct,web"},
	}
	suivie := []sourceTW{{Source: "fichier:/var/log/nginx/access.log", Suivi: true}}
	sources := []machineTW{{Nom: "vps", Sources: suivie}, {Nom: "web1", Sources: suivie}, {Nom: "exclue", Exclue: true, Sources: suivie},
		{Nom: "sans-source", Sources: []sourceTW{{Source: "docker:x", Suivi: false}}}, {Nom: "attente", Sources: suivie}, {Nom: "inconnue", Sources: suivie}}
	l, anciens, trop := selectionDirectTW(ms, sources, "")
	if len(l) != 1 || l[0] != (suivieTW{"vps", 1}) || len(anciens) != 1 || anciens[0] != "web1" || trop != 0 {
		t.Errorf("sélection : %v, anciens %v, trop %d", l, anciens, trop)
	}
	if l, _, _ = selectionDirectTW(ms, sources, "web1"); len(l) != 0 {
		t.Errorf("filtre machine : %v", l)
	}
	// Plus de 20 : 20 suivies, le reste compté.
	ms, sources = nil, nil
	for i := 0; i < 25; i++ {
		n := "m" + string(rune('a'+i))
		ms = append(ms, flotte.InfoMachine{ID: int64(i + 1), Nom: n, Statut: "approuvee", Type: "agent", Version: "1", Capacites: "direct,web"})
		sources = append(sources, machineTW{Nom: n, Sources: suivie})
	}
	if l, _, trop = selectionDirectTW(ms, sources, ""); len(l) != direct.MaxMachinesReseau || trop != 5 {
		t.Errorf("25 machines : %d suivies, %d de trop", len(l), trop)
	}
}

// De bout en bout : page « En direct », flux (début, points, fin),
// réglage du détail envoyé aux agents, page en anglais.
func TestTraficWebDirect(t *testing.T) {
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
	if code, _, _ := b.get(cl, "/web-traffic/live"); code != http.StatusNotFound {
		t.Fatalf("module décoché : flux %d", code)
	}
	v := url.Values{"csrf": {b.csrf(cl, "/settings/features")}, "action": {"fonctions"}, "module_trafic_web": {"1"}}
	if code, _, _ := b.post(cl, "/settings/features", v); code != http.StatusSeeOther {
		t.Fatalf("modules : %d", code)
	}

	code, corps, _ := b.get(cl, "/web-traffic?periode=direct")
	if code != http.StatusOK {
		t.Fatalf("page : %d", code)
	}
	for _, a := range []string{`data-twd="/web-traffic/live"`, "● En direct", "Pas de direct (agent à mettre à jour) : web1",
		`<a href="/web-traffic/requests">onglet « Requêtes HTTP »`} {
		if !strings.Contains(corps, a) {
			t.Errorf("page : %q absent", a)
		}
	}
	if strings.Contains(corps, "Requêtes par minute") || strings.Contains(corps, "Défilé") {
		t.Error("page en direct : courbe de l'historique ou défilé montrés")
	}
	// GeoIP coupée : pas de carte du monde en direct (SPEC § 242).
	if strings.Contains(corps, "data-twd-carte") {
		t.Error("page en direct : carte du monde sans GeoIP")
	}
	// GeoIP active : carte, tous les pays à 0, « vos serveurs » au pays réglé.
	b.c.opt.GeoIP = &geoip.Base{Dossier: t.TempDir()}
	ri := lireInterface(ctx, b.c.db)
	ri.GeoIP, ri.PaysCarte = true, "DE"
	if js, err := json.Marshal(ri); err != nil || ecrireReglage(ctx, b.c.db, "interface", string(js), "test", b.h.maintenant()) != nil {
		t.Fatal("réglage GeoIP", err)
	}
	_, corps, _ = b.get(cl, "/web-traffic?periode=direct")
	de := centresPays["DE"]
	for _, a := range []string{"data-twd-carte", `data-code="FR" data-nom="France"`, "data-twd-traits", "data-twd-pays",
		fmt.Sprintf(`data-maison="%v,%v"`, de[0], de[1])} {
		if !strings.Contains(corps, a) {
			t.Errorf("carte du direct : %q absent", a)
		}
	}
	if strings.Contains(corps, `class="pays n1"`) {
		t.Error("carte du direct : pays colorés avant le premier relevé")
	}
	b.c.opt.GeoIP = nil
	// Carte du réglage : Réglages › Trafic web (SPEC § 219.15).
	if _, corps, _ = b.get(cl, "/settings/web-traffic"); !strings.Contains(corps, `action="/web-traffic/detail"`) ||
		!strings.Contains(corps, `name="detail" value="1" checked`) || !strings.Contains(corps, "Adresses des clients") {
		t.Error("réglages : carte « Chemins, adresses et requêtes » absente")
	}
	// Filtre gardé dans l'adresse du flux.
	if _, corps, _ = b.get(cl, "/web-traffic?periode=direct&site=a.example.org"); !strings.Contains(corps, `data-twd="/web-traffic/live?site=a.example.org"`) ||
		!strings.Contains(corps, "Classements : toute la machine") {
		t.Error("filtre site : adresse du flux")
	}

	// Flux : début, mode « web » demandé à l'agent de vps seulement.
	if code, _, _ := b.get(b.client(), "/web-traffic/live"); code == http.StatusOK {
		t.Fatal("flux sans connexion")
	}
	if code, _, _ := b.get(cl, "/web-traffic/live?machine=web1"); code != http.StatusConflict {
		t.Errorf("agent trop ancien : %d (409 attendu)", code)
	}
	resp, err := cl.Get(b.srv.URL + "/web-traffic/live")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("flux : %v %v", err, resp)
	}
	defer resp.Body.Close()
	lu := bufio.NewReader(resp.Body)
	if e := lireEvenement(t, lu); !strings.HasPrefix(e, `debut {"machines":["vps"],"max":900,`) {
		t.Fatalf("début : %s", e)
	}
	if hub.Mode(idVps) != protocole.DirectModeWeb || hub.NbAbonnes() != 1 {
		t.Fatalf("mode : %q", hub.Mode(idVps))
	}
	m := b.h.maintenant().UnixMilli()
	l := protocole.DirectLigne{T: m, Site: "a.example.org", Methode: "GET", Chemin: "/<script>", Code: 404, Duree: 0.002, Octets: 5, Client: "198.51.100.7", Logiciel: "zgrab"}
	hub.Recevoir(idVps, protocole.Direct{T: m, Reseau: true, Web: webTest("a.example.org", "traefik", 4, 1, 0, l)})
	e := lireEvenement(t, lu)
	if !strings.HasPrefix(e, "point ") {
		t.Fatalf("point : %s", e)
	}
	var p struct {
		N     int          `json:"n"`
		Sites []siteFluxTW `json:"sites"`
		Rangs rangsTW      `json:"rangs"`
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(e, "point ")), &p); err != nil {
		t.Fatal(err)
	}
	// Plus de lignes ici (page Requêtes, SPEC § 219.16).
	if p.N != 5 || len(p.Sites) != 1 || p.Sites[0].Serveur != "traefik" || strings.Contains(e, `"lignes"`) {
		t.Errorf("point : %s", e)
	}
	// Texte venu des journaux : jamais rendu par le serveur (échappé en JSON,
	// posé avec textContent par la page).
	if strings.Contains(e, "<script>") {
		t.Error("chemin non échappé dans le flux")
	}
	resp.Body.Close()
	for i := 0; i < 100 && hub.NbAbonnes() != 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if hub.NbAbonnes() != 0 {
		t.Fatal("page fermée : toujours abonnée")
	}

	// Réglage du détail : envoyé aux agents, page le dit.
	v = url.Values{"csrf": {b.csrf(cl, "/web-traffic")}, "adresses": {"masquees"}, "retour": {"/web-traffic?periode=direct"}}
	if code, _, h := b.post(cl, "/web-traffic/detail", v); code != http.StatusSeeOther || !strings.HasPrefix(h.Get("Location"), "/web-traffic?periode=direct") {
		t.Fatalf("réglage : %d %s", code, h.Get("Location"))
	}
	doc, _, _ := flotte.ConfigMachine(ctx, b.c.db, idVps)
	if c := string(doc); !strings.Contains(c, `"trafic_web_sans_detail":true`) || !strings.Contains(c, `"trafic_web_adresses":"masquees"`) {
		t.Errorf("agent : %s", c)
	}
	if _, corps, _ = b.get(cl, "/web-traffic?periode=direct"); !strings.Contains(corps, "Chemins, adresses et requêtes coupés") || strings.Contains(corps, "tw-vers-rq") {
		t.Error("détail coupé : page")
	}
	v.Set("adresses", "n'importe quoi")
	v.Set("detail", "1")
	b.post(cl, "/web-traffic/detail", v)
	doc, _, _ = flotte.ConfigMachine(ctx, b.c.db, idVps)
	if c := string(doc); !strings.Contains(c, `"trafic_web_sans_detail":true`) {
		t.Errorf("valeur invalide enregistrée : %s", c)
	}
	n := b.nbAudit("reglages_trafic_web")
	if n == 0 {
		t.Error("réglage non audité")
	}

	// Anglais.
	b.post(cl, "/account/language", url.Values{"csrf": {b.csrf(cl, "/account")}, "langue": {"en"}, "retour": {"/web-traffic"}})
	_, en, _ := b.get(cl, "/web-traffic?periode=direct")
	for _, a := range []string{"● Live", "No live view (agent to update): web1", "Paths, addresses and requests"} {
		if !strings.Contains(en, a) {
			t.Errorf("anglais : %q absent", a)
		}
	}
	for _, x := range []string{"Défilé", "Adresses des clients", "Chemins, adresses"} {
		if strings.Contains(en, x) {
			t.Errorf("anglais : %q encore en français", x)
		}
	}
}

// releveWebPlein : relevé web au pire cas (20 sites, classements pleins,
// 50 lignes aux chemins longs ; page Requêtes : 200).
func releveWebPlein(m int64) *protocole.DirectWeb {
	return releveWebLignes(m, protocole.DirectWebLignes)
}

func releveWebLignes(m int64, nLignes int) *protocole.DirectWeb {
	w := &protocole.DirectWeb{Vues: 5000}
	for i := 0; i < protocole.DirectWebSites; i++ {
		s := protocole.DirectWebSite{Site: "site" + strconv.Itoa(i) + ".example.org", Serveur: "nginx", Envoye: 1e6}
		s.Classes = [protocole.DirectWebClasses]int{200, 20, 20, 5, 0, 0}
		s.Seaux = [protocole.DirectWebNbSeaux]int{50, 50, 50, 50, 20, 10, 5, 5, 5}
		w.Sites = append(w.Sites, s)
	}
	for i := 0; i < protocole.DirectWebListe; i++ {
		n := strconv.Itoa(i)
		w.Chemins = append(w.Chemins, protocole.DirectCompte{Nom: "/" + strings.Repeat("dossier/", 24) + n, N: 100 - i})
		w.Clients = append(w.Clients, protocole.DirectCompte{Nom: "192.0.2." + n, N: 100 - i, E4xx: 100 - i})
		w.Logiciels = append(w.Logiciels, protocole.DirectCompte{Nom: "Outil" + n, N: 100 - i})
		w.Methodes = append(w.Methodes, protocole.DirectCompte{Nom: "M" + n, N: 100 - i})
		w.Codes = append(w.Codes, protocole.DirectCompte{Nom: strconv.Itoa(200 + i), N: 100 - i})
	}
	w.Requetes, w.Retenues = nLignes > protocole.DirectWebLignes, nLignes
	for i := 0; i < nLignes; i++ {
		w.Lignes = append(w.Lignes, protocole.DirectLigne{T: m, Site: "site1.example.org", Methode: "GET", Chemin: "/" + strings.Repeat("dossier/", 24),
			Code: 200, Duree: 0.05, Octets: 1000, Client: "192.0.2." + strconv.Itoa(i), Logiciel: "Firefox"})
	}
	return w
}

// Coût d'une seconde de flux, pire cas : 20 machines, relevés pleins.
func BenchmarkSecondeTW(b *testing.B) {
	h := direct.Nouveau()
	var l []suivieTW
	var ids []int64
	for i := 1; i <= direct.MaxMachinesReseau; i++ {
		l = append(l, suivieTW{"m" + strconv.Itoa(i), int64(i)})
		ids = append(ids, int64(i))
	}
	h.AbonnerWeb(ids)
	k := &cumulTW{pays: func(string) string { return "" }}
	dernier := make([]int64, len(l))
	t := time.Unix(1_800_000_000, 0)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		t = t.Add(time.Second)
		for _, s := range l {
			h.Recevoir(s.id, protocole.Direct{T: t.UnixMilli(), Web: releveWebPlein(t.UnixMilli())})
		}
		p, _ := secondeTW(k, h, l, dernier, t)
		if _, err := json.Marshal(p); err != nil {
			b.Fatal(err)
		}
	}
}

// Mémoire du hub, pire cas : 20 machines × 120 relevés web pleins.
func TestMesureHubWebTW(t *testing.T) {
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
	h.AbonnerWeb(ids)
	for s := int64(0); s < direct.GardesWeb; s++ {
		for _, id := range ids {
			h.Recevoir(id, protocole.Direct{T: s * 1000, Web: releveWebPlein(s * 1000)})
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&apres)
	n, d := 0, 0
	for _, id := range ids {
		for _, p := range h.WebDepuis(id, -1) {
			n++
			if p.Web.Lignes != nil {
				d++
			}
		}
	}
	t.Logf("hub : %d relevés web gardés (%d avec le détail), %.1f Mo", n, d, float64(apres.HeapAlloc-avant.HeapAlloc)/1e6)
	if n != direct.MaxMachinesReseau*direct.GardesWeb || d != direct.MaxMachinesReseau*direct.DetailWeb {
		t.Errorf("relevés gardés : %d, avec détail %d", n, d)
	}
	runtime.KeepAlive(h)
}
