// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/direct"
)

// parcDirectBP : a01…a12 (agents avec le direct, a12 la plus gourmande),
// « vieille » (la plus gourmande, agent sans le direct), pve1 (nœud Proxmox
// dont a03 est un conteneur LXC), « switch » (équipement sans agent).
func parcDirectBP(t *testing.T, b *banc) map[string]int64 {
	t.Helper()
	net := func(nom, inst string, bps float64) serieTest {
		return serieTest{[]string{"__name__", nom, "instance", inst, "device", "eth0"}, debitSimule(bps)}
	}
	var series []serieTest
	noms := []string{"vieille", "pve1", "switch"}
	for i := 1; i <= 12; i++ {
		n := fmt.Sprintf("a%02d", i)
		noms = append(noms, n)
		series = append(series, net("node_network_receive_bytes_total", n, float64(i)*1e6), net("node_network_transmit_bytes_total", n, float64(i)*1e5))
	}
	series = append(series, net("node_network_receive_bytes_total", "vieille", 50e6), net("node_network_receive_bytes_total", "pve1", 0.5e6),
		net("node_network_receive_bytes_total", "switch", 80e6),
		serieTest{[]string{"__name__", "mirador_pve_invite_info", "instance", "pve1", "id", "200", "type", "lxc", "nom", "a03", "noeud", "pve1"}, constante(1)})
	b.metriquesSimulees(t, series)
	b.machinesApprouvees(t, noms...)
	for _, q := range []string{
		`UPDATE machines SET version_agent = '0.6.38', capacites = 'surveillance,direct'`,
		`UPDATE machines SET version_agent = '0.6.10', capacites = 'surveillance' WHERE nom = 'vieille'`,
		`UPDATE machines SET version_agent = '' WHERE nom = 'switch'`,
		`UPDATE machines SET site = 'maison' WHERE nom IN ('a01', 'a02', 'a03', 'a04', 'a05', 'a06', 'vieille', 'pve1')`,
		`UPDATE machines SET site = 'bureau' WHERE nom IN ('a07', 'a08', 'a09', 'a10', 'a11', 'a12')`,
		`UPDATE machines SET env = 'vm' WHERE nom = 'a05'`,
	} {
		if _, err := b.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	ids := map[string]int64{}
	rows, err := b.db.Query(`SELECT nom, id FROM machines`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		var id int64
		_ = rows.Scan(&n, &id)
		ids[n] = id
	}
	return ids
}

// lignesBPD : machines du tableau du direct, dans l'ordre.
func lignesBPD(corps string) []string {
	var out []string
	for _, m := range strings.Split(corps, `<tr data-bpd-machine="`)[1:] {
		out = append(out, m[:strings.IndexByte(m, '"')])
	}
	return out
}

// Période 15 min (maquette du 30/11) : en tête après « En direct », toutes
// les catégories, bandeau de mise à jour, retards ; le corps se recharge par
// /fragments/bandwidth toutes les 30 s ; cache de 25 s.
func TestBandePassanteQuinzeMinutes(t *testing.T) {
	b := nouveauBanc(t)
	b.c.opt.Direct = direct.Nouveau()
	parcBP(t, b)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	code, corps, _ := b.get(cl, "/bandwidth?periode=15min&site=maison")
	if code != http.StatusOK {
		t.Fatalf("page : %d", code)
	}
	for _, attendu := range []string{`aria-current="page">15 min</a>`,
		`data-rafraichir="/fragments/bandwidth?periode=15min&amp;site=maison" data-intervalle="30"`,
		`data-bp-auto="30" role="status">volume sur 15 min · mis à jour il y a <b data-bp-il-y-a>0 s</b>`, `<i data-bp-progres></i>`,
		// Retards de chaque source : dans l'aide repliée.
		"Retard : machines et VM ~30 s, conteneurs et appareils UniFi ~1 min, adresses IP 1 à 2 min.",
		// Onglets des sources, sur 15 min.
		">VM Proxmox <b>", ">Appareils UniFi <b>", ">Conteneurs <b>", `<a href="/machines/web1">web1</a>`,
		`href="/machines/web1?periode=15m#r-reseau">Courbe ›</a>`,
	} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("15 min : %q absent", attendu)
		}
	}
	// Ordre des périodes : En direct, 15 min, 1 h, 24 h, 7 j.
	i0, i1, i2 := strings.Index(corps, `class="bp-p-direct"`), strings.Index(corps, ">15 min</a>"), strings.Index(corps, ">1 h</a>")
	if i0 < 0 || i0 > i1 || i1 > i2 {
		t.Errorf("ordre des périodes : %d %d %d", i0, i1, i2)
	}
	// Hors de l'onglet Machines : « En direct » grisé (machines seulement),
	// et un direct demandé sur une autre source ouvre l'onglet Machines.
	if _, cv, _ := b.get(cl, "/bandwidth?periode=15min&vue=vm"); !strings.Contains(cv, `<span class="bp-p-direct grise" title="En direct : machines seulement" aria-disabled="true">`) ||
		strings.Contains(cv, `href="/bandwidth?periode=direct`) {
		t.Error("onglet VM : « En direct » grisé attendu")
	}
	if _, cv, _ := b.get(cl, "/bandwidth?periode=direct&vue=vm"); !strings.Contains(cv, `class="actif" aria-current="page">Machines</a>`) {
		t.Error("direct sur l'onglet VM : onglet Machines attendu")
	}
	// Cache de 25 s pour cette période (60 s pour les autres).
	b.c.cacheBP.mu.Lock()
	e15 := b.c.cacheBP.mesures["15min"].expire.Sub(b.h.maintenant())
	b.c.cacheBP.mu.Unlock()
	if e15 != 25*time.Second {
		t.Errorf("cache 15 min : %v (25 s attendues)", e15)
	}
	b.get(cl, "/bandwidth?periode=1h")
	b.c.cacheBP.mu.Lock()
	e1 := b.c.cacheBP.mesures["1h"].expire.Sub(b.h.maintenant())
	b.c.cacheBP.mu.Unlock()
	if e1 != 60*time.Second {
		t.Errorf("cache 1 h : %v", e1)
	}
	// 1 h : ni bandeau ni rechargement.
	if _, c1, _ := b.get(cl, "/bandwidth?periode=1h"); strings.Contains(c1, "data-rafraichir") || strings.Contains(c1, "data-bp-auto") {
		t.Error("1 h : rechargement proposé")
	}
	// Fragment : le corps seul (cartes et classements), même filtre.
	code, frag, _ := b.get(cl, "/fragments/bandwidth?periode=15min&site=maison")
	if code != http.StatusOK || strings.Contains(frag, "<h1>") || strings.Contains(frag, "<html") ||
		!strings.Contains(frag, "Reçu par le site maison") || !strings.Contains(frag, `<a href="/machines/web1">web1</a>`) {
		t.Errorf("fragment : %d %.300s", code, frag)
	}
	// Fragment après 30 s : relu (cache de 25 s dépassé).
	b.h.avancer(30 * time.Second)
	b.get(cl, "/fragments/bandwidth?periode=15min")
	b.c.cacheBP.mu.Lock()
	e15 = b.c.cacheBP.mesures["15min"].expire.Sub(b.h.maintenant())
	b.c.cacheBP.mu.Unlock()
	if e15 != 25*time.Second {
		t.Errorf("après 30 s : métriques pas relues (%v)", e15)
	}
	// Sans session : refusé (401 pour un appel de script).
	r, _ := http.NewRequest(http.MethodGet, b.srv.URL+"/fragments/bandwidth?periode=15min", nil)
	r.Header.Set("X-Requested-With", "mirador")
	resp, err := b.client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("fragment sans session : %d", resp.StatusCode)
	}
}

// « ● En direct » : machines seulement, autres catégories grisées, 10
// premières par débit de la dernière minute + épinglées, filtres et épingles
// dans l'adresse, agent trop ancien.
func TestBandePassanteDirectPage(t *testing.T) {
	b := nouveauBanc(t)
	b.c.opt.Direct = direct.Nouveau()
	parcDirectBP(t, b)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	code, corps, _ := b.get(cl, "/bandwidth?periode=direct")
	if code != http.StatusOK {
		t.Fatalf("page : %d", code)
	}
	for _, attendu := range []string{
		`class="bp-p-direct actif" aria-current="page"><span class="point-direct" aria-hidden="true"></span>En direct</a>`,
		// Autres sources : onglets vers la période 15 min (pas mesurées en direct).
		`href="/bandwidth?periode=15min&amp;vue=vm" class="">VM Proxmox</a>`, `href="/bandwidth?periode=15min&amp;vue=adresses" class="">Adresses IP</a>`,
		`class="actif" aria-current="page">Machines</a>`,
		// Bandeau (dans la ligne « Quand »), Pause, cartes, tableau.
		"<strong data-bpd-titre>En direct</strong><span data-bpd-etat>9 machines suivies · chaque seconde · s'arrête dans 15 min</span>", "data-bpd-pause>Pause</button>",
		"↓ Reçu", "↑ Envoyé", "En tête en ce moment", "60 dernières secondes", ">Part</th>",
		"reçu (au-dessus)", "envoyé (en dessous)",
		// Filtres : une recherche, les épinglées ; le site en haut, relié au formulaire.
		`<select name="site" form="bpd-filtres" data-envoyer>`, `id="bpd-filtres"`,
		`<input type="search" name="nom"`, "Seulement celles marquées ☆ (<span data-bpd-nb-epingles>0</span>)",
		// Agent trop ancien : moyenne de la minute.
		`<tr data-bpd-machine="vieille" data-bpd-top class="bpd-ancien">`, "en direct : agent à mettre à jour", "50,0 Mbit/s",
		// Type et rôle : invité Proxmox (LXC), fiche (VM).
		`aria-pressed="false" aria-label="Toujours suivre a12"`, `<a href="/machines/a12">a12</a><small>bureau · autre</small>`,
		`<small>maison · VM</small>`,
	} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("direct : %q absent", attendu)
		}
	}
	// Machines : les 10 premières (vieille comprise), ni switch (sans agent) ni a01-a03.
	if l := strings.Join(lignesBPD(corps), ","); l != "vieille,a12,a11,a10,a09,a08,a07,a06,a05,a04" {
		t.Errorf("machines suivies : %s", l)
	}
	// Flux : les machines avec le direct seulement.
	if !strings.Contains(corps, `data-bpd="/bandwidth/live?m=a12%2ca11%2ca10%2ca09%2ca08%2ca07%2ca06%2ca05%2ca04"`) &&
		!strings.Contains(corps, `data-bpd="/bandwidth/live?m=a12%2Ca11%2Ca10%2Ca09%2Ca08%2Ca07%2Ca06%2Ca05%2Ca04"`) {
		t.Errorf("adresse du flux : %s", trouverBPD(corps, `data-bpd="`))
	}
	// Ni classements des autres sources ni filtre Type (retiré le 21/12).
	if strings.Contains(corps, `id="bp-vm"`) || strings.Contains(corps, `name="type"`) {
		t.Error("direct : éléments des autres périodes")
	}
	// Filtres.
	for _, c := range []struct{ q, att string }{
		{"site=bureau", "a12,a11,a10,a09,a08,a07"},
		{"type=lxc", "a03"},
		{"type=vm", "a05"},
		{"type=physique", "pve1"},
		{"nom=A1", "a12,a11,a10"},
		{"type=inconnu&site=lune", "vieille,a12,a11,a10,a09,a08,a07,a06,a05,a04"},
		// Épinglée hors du top : suivie quand même ; seulement les épinglées.
		{"epingles=a01,a02", "vieille,a12,a11,a10,a09,a08,a07,a06,a05,a04,a02,a01"},
		{"epingles=a01&seules=1", "a01"},
		{"epingles=a01,a12&site=bureau", "a12,a11,a10,a09,a08,a07"},
	} {
		_, corps, _ := b.get(cl, "/bandwidth?periode=direct&"+c.q)
		if l := strings.Join(lignesBPD(corps), ","); l != c.att {
			t.Errorf("%s : %s (attendu %s)", c.q, l, c.att)
		}
	}
	// Épingles : dans l'adresse des liens (période 1 h aussi, sans les
	// filtres du direct), bouton pressé, compteur.
	_, corps, _ = b.get(cl, "/bandwidth?periode=direct&epingles=a01,a02&type=autre&nom=a0")
	for _, attendu := range []string{`aria-pressed="true" aria-label="Toujours suivre a01"`, "Seulement celles marquées ☆ (<span data-bpd-nb-epingles>2</span>)",
		`<input type="hidden" name="epingles" value="a01,a02" data-bpd-champ-epingles>`, `href="/bandwidth?epingles=a01%2Ca02&amp;periode=1h"`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("épingles : %q absent", attendu)
		}
	}
	// Épingles bornées à 10, machines inconnues et doublons écartés.
	_, corps, _ = b.get(cl, "/bandwidth?periode=direct&seules=1&epingles=inconnue,a01,a01,a02,a03,a04,a05,a06,a07,a08,a09,a10,a11,a12")
	if l := lignesBPD(corps); len(l) != 10 || !strings.Contains(corps, `name="epingles" value="a01,a02,a03,a04,a05,a06,a07,a08,a09,a10"`) || !strings.Contains(corps, `href="/bandwidth?epingles=a01%2Ca02%2Ca03%2Ca04%2Ca05%2Ca06%2Ca07%2Ca08%2Ca09%2Ca10&amp;periode=1h"`) || !strings.Contains(corps, "(<span data-bpd-nb-epingles>10</span>)") {
		t.Errorf("épingles bornées : %v", l)
	}
	// Sans hub du direct : pas de période « En direct » (24 h).
	b.c.opt.Direct = nil
	if _, corps, _ = b.get(cl, "/bandwidth?periode=direct"); strings.Contains(corps, "bp-p-direct") || !strings.Contains(corps, `aria-current="page">24 h</a>`) {
		t.Error("sans direct : période proposée")
	}
}

// trouverBPD : morceau de page après un repère (messages d'erreur).
func trouverBPD(corps, repere string) string {
	i := strings.Index(corps, repere)
	if i < 0 {
		return ""
	}
	return corps[i:min(len(corps), i+200)]
}

// Flux du direct : droits, ≤ 20 machines, ancien agent écarté, « réseau
// seulement » demandé (le complet gagne avec une page de machine), un
// message par seconde (nom, reçu, envoyé), historique, session fermée.
func TestBandePassanteDirectFlux(t *testing.T) {
	ancienV, ancienR := verifFlux, rythmeDirectBP
	verifFlux, rythmeDirectBP = 0, 50*time.Millisecond
	t.Cleanup(func() { verifFlux, rythmeDirectBP = ancienV, ancienR })
	b := nouveauBanc(t)
	hub := direct.Nouveau()
	b.c.opt.Direct = hub
	ids := parcDirectBP(t, b)
	// Sans session : refusé.
	if code, _, _ := b.get(b.client(), "/bandwidth/live?m=a12"); code == http.StatusOK {
		t.Fatal("flux sans connexion")
	}
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	// Plus de 20 machines : refusé ; aucune avec le direct : 409.
	vingtEtUne := strings.Repeat("a01,", 20) + "a02"
	if code, _, _ := b.get(cl, "/bandwidth/live?m="+vingtEtUne); code != http.StatusBadRequest {
		t.Errorf("21 machines : %d", code)
	}
	for _, m := range []string{"vieille", "switch", "inconnue", ""} {
		if code, _, _ := b.get(cl, "/bandwidth/live?m="+m); code != http.StatusConflict {
			t.Errorf("%q : %d (409 attendu)", m, code)
		}
	}
	ouvrir := func() (*bufio.Reader, func()) {
		resp, err := cl.Get(b.srv.URL + "/bandwidth/live?m=a12,a11,vieille,inconnue,a12")
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("flux : %v %v", err, resp)
		}
		if resp.Header.Get("Content-Type") != "text/event-stream; charset=utf-8" {
			t.Errorf("en-têtes : %v", resp.Header)
		}
		return bufio.NewReader(resp.Body), func() { resp.Body.Close() }
	}
	lu, fermer := ouvrir()
	e := lireEvenement(t, lu)
	if !strings.HasPrefix(e, `debut {"machines":["a12","a11"],"max":900,`) {
		t.Fatalf("début : %s", e)
	}
	// Une seule place parmi les 50 ; réseau seulement demandé aux deux machines.
	if hub.NbAbonnes() != 1 || !hub.Reseau(ids["a12"]) || !hub.Reseau(ids["a11"]) || hub.Reste(ids["a12"]) == 0 || hub.Reste(ids["vieille"]) != 0 {
		t.Fatalf("abonnement : %d page(s), réseau %v", hub.NbAbonnes(), hub.Reseau(ids["a12"]))
	}
	// Une page de la machine a12 s'ouvre : le relevé complet gagne.
	page, _, _ := hub.Abonner(ids["a12"])
	if hub.Reseau(ids["a12"]) || !hub.Reseau(ids["a11"]) {
		t.Error("page de machine : le relevé complet doit gagner")
	}
	hub.Desabonner(page)
	if !hub.Reseau(ids["a12"]) {
		t.Error("page de machine fermée : retour au réseau seulement")
	}
	// Un relevé « réseau seulement » de a12, un relevé complet (ancien
	// agent qui ignore le mode) de a11 : les deux passent, réseau seul.
	m := b.h.maintenant().UnixMilli()
	hub.Recevoir(ids["a12"], protocole.Direct{T: m, NetRecu: 1250000.4, NetEnvoye: 62500, Reseau: true})
	hub.Recevoir(ids["a11"], protocole.Direct{T: m, CPU: 40, NetRecu: 1000, NetEnvoye: 10, Processus: []protocole.ProcessusDirect{{PID: 1, Nom: "<b>"}}})
	// Les deux relevés arrivent dans le même message, ou dans deux (si la
	// seconde est tombée entre les deux).
	e = lireEvenement(t, lu)
	if !strings.Contains(e, `["a11",1000,10]`) {
		e2 := lireEvenement(t, lu)
		if e != fmt.Sprintf(`point {"t":%d,"m":[["a12",1250000,62500]]}`, m) || e2 != fmt.Sprintf(`point {"t":%d,"m":[["a11",1000,10]]}`, m) {
			t.Fatalf("points : %s / %s", e, e2)
		}
	} else if e != fmt.Sprintf(`point {"t":%d,"m":[["a12",1250000,62500],["a11",1000,10]]}`, m) {
		t.Fatalf("point : %s", e)
	}
	if strings.Contains(e, "<b>") || strings.Contains(e, "cpu") {
		t.Error("le message ne doit porter que le réseau")
	}
	// Rien de neuf : pas de message répété (le même relevé n'est pas renvoyé).
	hub.Recevoir(ids["a12"], protocole.Direct{T: m + 1, NetRecu: 5, NetEnvoye: 6, Reseau: true})
	if e = lireEvenement(t, lu); e != fmt.Sprintf(`point {"t":%d,"m":[["a12",5,6]]}`, m) {
		t.Fatalf("deuxième point : %s", e)
	}
	fermer()
	for i := 0; i < 100 && hub.NbAbonnes() != 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if hub.NbAbonnes() != 0 {
		t.Fatal("page fermée : toujours abonnée")
	}
	// Nouvelle ouverture : les relevés en mémoire remplissent les courbes.
	lu, fermer = ouvrir()
	defer fermer()
	if e = lireEvenement(t, lu); !strings.Contains(e, fmt.Sprintf(`"histo":{"a11":[[%d,1000,10]],"a12":[[%d,1250000,62500],[%d,5,6]]}`, m, m, m+1)) {
		t.Errorf("historique : %s", e)
	}
	// Session fermée : le flux est coupé.
	b.c.sessions.FermerUtilisateur(1, "")
	hub.Recevoir(ids["a12"], protocole.Direct{T: m + 2, Reseau: true})
	if e = lireEvenement(t, lu); strings.HasPrefix(e, "point ") {
		e = lireEvenement(t, lu)
	}
	if e != `fin {"raison":"session"}` {
		t.Fatalf("session fermée : %q", e)
	}
	fluxFerme(t, lu)
}

// 50 pages en direct au plus (toutes pages confondues) : la page Bande
// passante est refusée (429) quand elles sont prises.
func TestBandePassanteDirectPlein(t *testing.T) {
	b := nouveauBanc(t)
	hub := direct.Nouveau()
	b.c.opt.Direct = hub
	parcDirectBP(t, b)
	for i := 0; i < direct.MaxAbonnes; i++ {
		if _, _, ok := hub.Abonner(int64(1000 + i)); !ok {
			t.Fatal("refus trop tôt")
		}
	}
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	if code, _, _ := b.get(cl, "/bandwidth/live?m=a12"); code != http.StatusTooManyRequests {
		t.Errorf("hub plein : %d", code)
	}
}

// releveReseauBP : relevé « réseau seulement » tel que l'agent l'envoie.
var releveReseauBP = []byte(`{"t":1764500000000,"cpu":0,"coeurs":0,"charge":0,"mem_utilisee":0,"mem_totale":0,"net_recu":12345678.9,"net_envoye":1234567.8,"disque_lu":0,"disque_ecrit":0,"reseau":true}`)

// dixMachinesBP : hub avec 10 machines regardées par la page Bande passante.
func dixMachinesBP() (*direct.Hub, []suivieBP) {
	h := direct.Nouveau()
	var l []suivieBP
	var ids []int64
	for i := 0; i < 10; i++ {
		l = append(l, suivieBP{fmt.Sprintf("serveur-%02d", i), int64(i + 1)})
		ids = append(ids, int64(i+1))
	}
	h.AbonnerReseau(ids)
	return h, l
}

// Coût serveur d'une seconde de direct pour 10 machines (mesure du 30/11) :
// les 10 relevés reçus (décodage, contrôle, rangement) et le message envoyé
// à la page.
func BenchmarkSecondeDirectBP(b *testing.B) {
	h, l := dixMachinesBP()
	dernier := make([]int64, len(l))
	t := time.Now()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		t = t.Add(time.Second)
		for _, s := range l {
			var d protocole.Direct
			if err := json.Unmarshal(releveReseauBP, &d); err != nil || d.Valider() != nil {
				b.Fatal(err)
			}
			d.T = t.UnixMilli()
			h.Recevoir(s.id, d)
		}
		if _, err := json.Marshal(secondeDirectBP(h, l, dernier, t)); err != nil {
			b.Fatal(err)
		}
	}
}

// Mémoire gardée pour 10 machines (5 min de relevés chacune) et taille des
// messages (mesure du 30/11, go test -run MesureDirectBP -v).
func TestMesureDirectBP(t *testing.T) {
	var avant, apres runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&avant)
	h, l := dixMachinesBP()
	debut := time.Now()
	for k := 0; k < direct.Gardes; k++ {
		for _, s := range l {
			var d protocole.Direct
			_ = json.Unmarshal(releveReseauBP, &d)
			d.T = debut.Add(time.Duration(k) * time.Second).UnixMilli()
			h.Recevoir(s.id, d)
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&apres)
	t.Logf("mémoire du hub, 10 machines × %d relevés : %d Ko", direct.Gardes, (int64(apres.HeapAlloc)-int64(avant.HeapAlloc))/1024)
	dernier := make([]int64, len(l))
	b, _ := json.Marshal(secondeDirectBP(h, l, dernier, debut.Add(direct.Gardes*time.Second)))
	if len(b) > 600 {
		t.Errorf("message d'une seconde trop gros : %d octets", len(b))
	}
	t.Logf("message SSE d'une seconde, 10 machines : %d octets (%d avec l'en-tête « event »)", len(b), len(b)+len("event: point\ndata: \n\n"))
	var histo int
	for _, s := range l {
		hs, _ := json.Marshal(h.Historique(s.id, debut.Add((direct.Gardes-60)*time.Second).UnixMilli()))
		histo += len(hs)
	}
	t.Logf("message de début (60 s d'historique), 10 machines : ~%d octets", histo)
	runtime.KeepAlive(h)
}
