// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// seriesHotesTest : cas du retour du 13/12. Un switch UniFi voit sur son
// port 5 l'hôte Proxmox et ses VM (une avec agent, une sans agent mais
// nommée, une adresse de VM sans nom) ; deux appareils physiques sur le
// port 9 ; un VPS sans switch, en accès Internet direct.
func seriesHotesTest() []serieTest {
	s := func(nom, inst string, v ...string) []string {
		return append([]string{"__name__", nom, "instance", inst}, v...)
	}
	lien := func(nom, mac, port string) serieTest {
		return serieTest{s("mirador_unifi_lien_info", "unifi", "name", nom, "mac", mac, "parent_mac", "74:ac:b9:00:00:01", "parent_port", port, "type", "filaire", "genre", "client"), constante(1000)}
	}
	return []serieTest{
		// Agents : MAC, route par défaut, cartes.
		{s("mirador_adresse_info", "proxmox", "mac", "a8:a1:59:00:00:01", "adresse", "192.168.35.1", "interface", "vmbr0", "principale", "1"), constante(1)},
		{s("mirador_adresse_info", "pbs", "mac", "bc:24:11:00:00:10", "adresse", "192.168.35.5", "interface", "ens18", "principale", "1"), constante(1)},
		{s("mirador_adresse_info", "vps1", "mac", "fa:16:3e:00:00:01", "adresse", "51.38.10.20", "interface", "eth0", "principale", "1"), constante(1)},
		{s("node_network_receive_bytes_total", "pbs", "device", "ens18"), compteurOctets(30)},
		{s("node_network_transmit_bytes_total", "pbs", "device", "ens18"), compteurOctets(3)},
		{s("node_network_receive_bytes_total", "vps1", "device", "eth0"), compteurOctets(12)},
		{s("node_network_transmit_bytes_total", "vps1", "device", "eth0"), compteurOctets(5)},
		// Invités Proxmox.
		{s("mirador_pve_invite_info", "proxmox", "id", "100", "type", "qemu", "nom", "pbs", "noeud", "proxmox"), constante(1)},
		{s("mirador_pve_invite_info", "proxmox", "id", "101", "type", "qemu", "nom", "gladys", "noeud", "proxmox"), constante(1)},
		// UniFi : le switch, ses clients filaires, les compteurs du port 5.
		{s("unpoller_device_info", "unifi", "name", "USW-24", "mac", "74:ac:b9:00:00:01", "ip", "192.168.35.4", "type", "usw"), constante(1)},
		lien("proxmox", "a8:a1:59:00:00:01", "5"),
		lien("pbs", "bc:24:11:00:00:10", "5"),
		lien("gladys", "bc:24:11:00:00:11", "5"),
		lien("", "bc:24:11:00:00:12", "5"),
		lien("imprimante", "00:de:ad:00:00:01", "9"),
		lien("pc-salon", "00:de:ad:00:00:02", "9"),
		{s("unpoller_device_port_transmit_bytes_total", "unifi", "name", "USW-24", "port_num", "5"), compteurOctets(990)},
		{s("unpoller_device_port_receive_bytes_total", "unifi", "name", "USW-24", "port_num", "5"), compteurOctets(4)},
		{s("unpoller_device_port_transmit_bytes_total", "unifi", "name", "USW-24", "port_num", "9"), compteurOctets(70)},
		{s("unpoller_device_port_receive_bytes_total", "unifi", "name", "USW-24", "port_num", "9"), compteurOctets(8)},
	}
}

// Retour du 13/12 : les VM d'un hôte passent sous lui, le débit d'un port
// n'est donné qu'une fois, un VPS est en « accès Internet direct ».
func TestSchemaHotesEtPortsPartages(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "proxmox", "pbs", "vps1", "isolee")
	b.metriquesSimulees(t, seriesHotesTest())

	ms, err := b.c.machines(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	q := &req{r: httptest.NewRequest(http.MethodGet, "/network-map", nil), t: b.h.maintenant()}
	p := b.c.construirePhysique(context.Background(), q, "", ms, nil, etatsAlertes{})
	h := p.parCle["m:proxmox"]
	if h == nil || h.genre != genreHote || h.parent == nil || h.parent.nom != "USW-24" {
		t.Fatalf("proxmox : pas un hôte sous le switch (%+v)", h)
	}
	if port, _ := h.lien.portDe(h.parent); port != "Port 5" || h.lien.cptA == "" && h.lien.cptB == "" {
		t.Errorf("proxmox : port %q, compteurs absents", port)
	}
	for _, x := range []struct {
		cle    string
		deduit bool
	}{{"m:pbs", false}, {"x:bc:24:11:00:00:11", false}, {"x:bc:24:11:00:00:12", true}} {
		a := p.parCle[x.cle]
		if a == nil || a.parent != h || a.lien.cptA != "" || a.lien.cptB != "" || a.lien.deduit != x.deduit {
			t.Errorf("%s : pas rangé sous proxmox (%+v)", x.cle, a)
		}
	}
	ng := p.parCle["ng:u:USW-24/9"]
	if ng == nil || ng.genre != genreNonGere || len(ng.enfants) != 2 || ng.parent == nil {
		t.Errorf("port 9 : pas de switch non géré déduit (%+v)", ng)
	}
	if len(p.directes) != 1 || p.directes[0].Nom != "vps1" || len(p.sansLien) != 1 || p.sansLien[0].Nom != "isolee" {
		t.Errorf("accès direct %v, sans lien %v", p.directes, p.sansLien)
	}

	// Vue physique : l'hôte et ses VM, les deux zones.
	_, corps, _ := b.get(cl, "/network-map?vue=physique")
	u := html.UnescapeString(corps)
	for _, attendu := range []string{">proxmox<", "hôte de VM", ">pbs<", ">gladys<", "ACCÈS INTERNET DIRECT (1)", ">vps1<", "BRANCHEMENT INCONNU (1)", ">isolee<", ">Switch non géré<"} {
		if !strings.Contains(u, attendu) {
			t.Errorf("vue physique : %q absent", attendu)
		}
	}

	// Débits : le port 5 une seule fois (sur l'hôte), la VM par sa carte,
	// le VPS par sa carte.
	_, corps, _ = b.get(cl, "/network-map?vue=debits")
	u = html.UnescapeString(corps)
	dessin, _, _ := strings.Cut(u, "Liens les plus chargés") // sans le volet
	if n := strings.Count(dessin, "↓ 990 M"); n != 1 {
		t.Errorf("débit du port 5 dessiné %d fois (attendu 1)", n)
	}
	if n := strings.Count(dessin, "↓ 70 M"); n != 1 {
		t.Errorf("débit du port 9 dessiné %d fois (attendu 1)", n)
	}
	for _, attendu := range []string{"p5 · ↓ 990 M ↑ 4 M", ">↓ 30 M ↑ 3 M<", ">↓ 12 M ↑ 5 M<"} {
		if !strings.Contains(u, attendu) {
			t.Errorf("débits : %q absent", attendu)
		}
	}
	// Volet du VPS : accès direct et débit.
	_, corps, _ = b.get(cl, "/network-map?vue=debits&sel=m:vps1")
	u = html.UnescapeString(corps)
	for _, attendu := range []string{"Internet direct", "↓ 12 Mbit/s ↑ 5 Mbit/s", `href="/machines/vps1"`} {
		if !strings.Contains(u, attendu) {
			t.Errorf("volet du VPS : %q absent", attendu)
		}
	}
	// Volet de pbs : rangé sous son hôte.
	_, corps, _ = b.get(cl, "/network-map?vue=physique&sel=m:pbs")
	if u := html.UnescapeString(corps); !strings.Contains(u, "hôte des VM (vue Hébergement)") || !strings.Contains(u, "proxmox") {
		t.Error("volet de pbs : hôte absent")
	}
	// Export complet : genre hôte, lien « héberge », Internet → VPS.
	_, corps, _ = b.get(cl, "/network-map/export?format=json&vue=physique")
	var x exportJSON
	if err := json.Unmarshal([]byte(corps), &x); err != nil {
		t.Fatalf("JSON : %v", err)
	}
	genres, liens := map[string]int{}, map[string]int{}
	for _, e := range x.Elements {
		genres[e.Genre]++
	}
	for _, l := range x.Liens {
		liens[l.Genre]++
	}
	if genres["hote"] != 1 || genres["internet"] != 1 || liens["heberge"] != 2 || liens["wan"] != 1 {
		t.Errorf("export : genres %v, liens %v", genres, liens)
	}
}

// fw : OPNsense sans agent (Telegraf, mesures pf_*), passerelle de tous les
// réseaux (retour du 13/12). Sans rien d'autre : routeur seul, Internet
// au-dessus, volet qui dit comment le relier. Son adresse LAN nommée « fw »
// dans l'IPAM, vue par UniFi sur le port 1 : il devient la racine, le
// switch dessous. Un LXC que le switch ne voit pas passe sous son hôte.
func TestSchemaPareFeuTelegraf(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "proxmox", "pbs", "vps1", "fw", "collecteur-lan")
	s := func(nom, inst string, v ...string) []string {
		return append([]string{"__name__", nom, "instance", inst}, v...)
	}
	series := append(seriesHotesTest(),
		serieTest{s("pf_entries", "fw", "host", "OPNsense.localdomain"), constante(120)},
		serieTest{s("mirador_pve_invite_info", "proxmox", "id", "200", "type", "lxc", "nom", "collecteur-lan", "noeud", "proxmox"), constante(1)},
	)
	b.metriquesSimulees(t, series)
	ms, err := b.c.machines(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	q := &req{r: httptest.NewRequest(http.MethodGet, "/network-map", nil), t: b.h.maintenant()}

	// 1. Rien ne relie fw au switch : routeur seul, pas « branchement inconnu ».
	p := b.c.construirePhysique(context.Background(), q, "", ms, nil, etatsAlertes{})
	fw := p.parCle["m:fw"]
	if fw == nil || fw.genre != genreRouteur || fw.parent != nil {
		t.Fatalf("fw : routeur racine attendu (%+v)", fw)
	}
	if lxc := p.parCle["m:collecteur-lan"]; lxc == nil || lxc.parent == nil || lxc.parent.machine != "proxmox" {
		t.Errorf("collecteur-lan : pas sous proxmox (%+v)", lxc)
	}
	for _, m := range p.sansLien {
		if m.Nom == "fw" || m.Nom == "collecteur-lan" {
			t.Errorf("%s encore en branchement inconnu", m.Nom)
		}
	}
	_, corps, _ := b.get(cl, "/network-map?vue=physique&sel=m:fw")
	u := html.UnescapeString(corps)
	for _, attendu := range []string{">fw<", "routeur", "Internet", "donner le nom « fw » à son adresse côté LAN"} {
		if !strings.Contains(u, attendu) {
			t.Errorf("fw seul : %q absent", attendu)
		}
	}

	// 2. Cas réel : adresse LAN de fw nommée « Fw » dans l'IPAM ; UniFi ne
	// la liste pas comme cliente, seule la table des MAC des ports 12 et 13
	// (LAG « LAGG Firewall ») la montre.
	b.activerIpamTest(t, cl)
	ts := b.h.maintenant().Unix()
	if _, err := b.db.Exec(`INSERT INTO ipam_adresses(octets, mac, adresse, nom, machine, interface, site, sources, premiere, derniere)
		VALUES (?, '7c:5a:1c:82:97:ee', '192.168.35.254', 'Fw', '', '', '', 4, ?, ?)`, ipamOctets("192.168.35.254"), ts-3600, ts); err != nil {
		t.Fatal(err)
	}
	usw := func(nom, port string, v ...string) []string {
		return append([]string{"__name__", nom, "instance", "unifi", "name", "USW-24", "port_num", port}, v...)
	}
	b.metriquesSimulees(t, append(series,
		serieTest{usw("mirador_unifi_port_mac_info", "12", "mac", "7c:5a:1c:82:97:ee"), constante(1)},
		serieTest{usw("mirador_unifi_port_mac_info", "13", "mac", "7c:5a:1c:82:97:ee"), constante(1)},
		serieTest{usw("mirador_unifi_port_lag_info", "13", "lag", "12"), constante(1)},
		serieTest{usw("unpoller_device_port_port_speed_bps", "12"), constante(1e9)},
		serieTest{usw("unpoller_device_port_port_speed_bps", "13"), constante(1e9)},
		serieTest{usw("unpoller_device_port_transmit_bytes_total", "12"), compteurOctets(300)},
		serieTest{usw("unpoller_device_port_transmit_bytes_total", "13"), compteurOctets(200)},
		serieTest{usw("unpoller_device_port_receive_bytes_total", "12"), compteurOctets(40)},
		serieTest{usw("unpoller_device_port_receive_bytes_total", "13"), compteurOctets(20)},
	))
	b.c.cache.mu.Lock()
	b.c.cache.tout = map[string]entreeRequete{} // nouvelles métriques : cache des requêtes vidé
	b.c.cache.mu.Unlock()
	_, corps, _ = b.get(cl, "/network-map?vue=physique&sel=m:fw")
	u = html.UnescapeString(corps)
	for _, attendu := range []string{"Branchés dessus (1)", "USW-24"} {
		if !strings.Contains(u, attendu) {
			t.Errorf("fw relié : %q absent", attendu)
		}
	}
	_, corps, _ = b.get(cl, "/network-map?vue=physique&sel="+url.QueryEscape("p:u:74:ac:b9:00:00:01"))
	if u := html.UnescapeString(corps); !strings.Contains(u, "fw · 2 Gbit/s") || !strings.Contains(u, "Port 12+13") {
		t.Error("volet du switch : branché sur fw par le LAG attendu")
	}
	// Le switch est sous fw (racine), lien de 2 Gbit/s, débits des deux
	// ports additionnés (fw → switch : ↓ = reçu par le switch).
	_, corps, _ = b.get(cl, "/network-map?vue=debits")
	if u := html.UnescapeString(corps); !strings.Contains(u, "→ p12+13 · ↓ 60 M ↑ 500 M") {
		t.Errorf("LAG : débit additionné absent")
	}
	if strings.Contains(u, "donner le nom") {
		t.Error("fw relié : conseil encore affiché")
	}
}

// Retour du 13/12 (SPEC § 218) : UniFi voit une adresse de plus sur le
// port du LAG vers fw (adresse CARP, autre interface…). Avant : un
// « Switch non géré » inventé entre fw et le switch UniFi. Maintenant le
// switch reste branché sur fw, l'adresse en plus passe sous fw (déduite).
func TestSchemaPortVersRouteur(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "proxmox", "pbs", "vps1", "fw")
	s := func(nom, inst string, v ...string) []string {
		return append([]string{"__name__", nom, "instance", inst}, v...)
	}
	usw := func(nom, port string, v ...string) []string {
		return append([]string{"__name__", nom, "instance", "unifi", "name", "USW-24", "port_num", port}, v...)
	}
	b.metriquesSimulees(t, append(seriesHotesTest(),
		serieTest{s("pf_entries", "fw", "host", "OPNsense.localdomain"), constante(120)},
		serieTest{s("mirador_adresse_info", "fw", "mac", "7c:5a:1c:82:97:ee", "adresse", "192.168.35.254", "interface", "lagg0", "principale", "1"), constante(1)},
		serieTest{usw("mirador_unifi_port_mac_info", "12", "mac", "7c:5a:1c:82:97:ee"), constante(1)},
		serieTest{usw("mirador_unifi_port_lag_info", "13", "lag", "12"), constante(1)},
		serieTest{s("mirador_unifi_lien_info", "unifi", "name", "", "mac", "00:00:5e:00:01:01", "parent_mac", "74:ac:b9:00:00:01",
			"parent_port", "13", "type", "filaire", "genre", "client"), constante(0)},
	))
	ms, err := b.c.machines(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	q := &req{r: httptest.NewRequest(http.MethodGet, "/network-map", nil), t: b.h.maintenant()}
	p := b.c.construirePhysique(context.Background(), q, "", ms, nil, etatsAlertes{})
	fw, sw, carp := p.parCle["m:fw"], p.parMac["74:ac:b9:00:00:01"], p.parMac["00:00:5e:00:01:01"]
	if fw == nil || fw.genre != genreRouteur || fw.parent != nil {
		t.Fatalf("fw : routeur racine attendu (%+v)", fw)
	}
	if sw == nil || sw.parent != fw || sw.lien == nil || sw.lien.deduit {
		t.Fatalf("switch UniFi : branché sur fw attendu (parent %+v)", sw.parent)
	}
	if port, _ := sw.lien.portDe(sw); port != "Port 12+13" {
		t.Errorf("port du switch vers fw : %q", port)
	}
	if carp == nil || carp.parent != fw || !carp.lien.deduit {
		t.Errorf("adresse en plus : sous fw, déduite, attendue (%+v)", carp)
	}
	if p.nonGeres != 1 { // seul le port 9 (imprimante, pc-salon) en a un
		t.Errorf("%d switchs non gérés, 1 attendu (port 9)", p.nonGeres)
	}
	for _, a := range p.appareils {
		if a.genre == genreNonGere && strings.Contains(a.cle, "/12") {
			t.Error("switch non géré inventé sur le port 12")
		}
	}
}

// relaisUnique : un seul équipement d'infrastructure, sinon rien.
func TestRelaisUnique(t *testing.T) {
	r := &appareilPhys{genre: genreRouteur}
	sw := &appareilPhys{genre: genreSwitch}
	pc := &appareilPhys{genre: genreInconnu}
	h := &appareilPhys{genre: genreHote}
	if relaisUnique([]*appareilPhys{pc, r}) != r || relaisUnique([]*appareilPhys{pc, h}) != nil ||
		relaisUnique([]*appareilPhys{r, sw}) != nil || relaisUnique([]*appareilPhys{pc}) != nil {
		t.Error("relaisUnique")
	}
}

// seriesNomsDifferents : retour du 18/12. La VM 102 s'appelle
// « dhcp-dns01 » dans Proxmox, mais son agent annonce « dhcpdns01 » ; la VM
// 103 (sans agent) est nommée « tele » par UniFi et « jellyfin » par
// Proxmox. Les deux sont vues sur le port 9, avec leur hôte.
func seriesNomsDifferents(avecMacs bool) []serieTest {
	s := func(nom, inst string, v ...string) []string {
		return append([]string{"__name__", nom, "instance", inst}, v...)
	}
	lien := func(nom, mac string) serieTest {
		return serieTest{s("mirador_unifi_lien_info", "unifi", "name", nom, "mac", mac, "parent_mac", "74:ac:b9:00:00:01", "parent_port", "9", "type", "filaire", "genre", "client"), constante(1000)}
	}
	series := []serieTest{
		{s("mirador_adresse_info", "proxmox", "mac", "a8:a1:59:00:00:01", "adresse", "192.168.35.1", "interface", "vmbr0", "principale", "1"), constante(1)},
		{s("mirador_adresse_info", "dhcpdns01", "mac", "bc:24:11:00:00:20", "adresse", "192.168.35.53", "interface", "ens18", "principale", "1"), constante(1)},
		{s("mirador_pve_invite_info", "proxmox", "id", "102", "type", "qemu", "nom", "dhcp-dns01", "noeud", "proxmox"), constante(1)},
		{s("mirador_pve_invite_info", "proxmox", "id", "103", "type", "qemu", "nom", "jellyfin", "noeud", "proxmox"), constante(1)},
		{s("unpoller_device_info", "unifi", "name", "USW-24", "mac", "74:ac:b9:00:00:01", "ip", "192.168.35.4", "type", "usw"), constante(1)},
		lien("proxmox", "a8:a1:59:00:00:01"),
		lien("dhcpdns01", "bc:24:11:00:00:20"),
		lien("tele", "bc:24:11:00:00:21"),
		{s("unpoller_device_port_transmit_bytes_total", "unifi", "name", "USW-24", "port_num", "9"), compteurOctets(70)},
		{s("unpoller_device_port_receive_bytes_total", "unifi", "name", "USW-24", "port_num", "9"), compteurOctets(8)},
	}
	if avecMacs {
		series = append(series,
			serieTest{s("mirador_pve_invite_mac", "proxmox", "id", "102", "type", "qemu", "mac", "bc:24:11:00:00:20"), constante(1)},
			serieTest{s("mirador_pve_invite_mac", "proxmox", "id", "103", "type", "qemu", "mac", "BC:24:11:00:00:21"), constante(1)})
	}
	return series
}

// Retour du 18/12 (SPEC § 241) : une VM nommée autrement dans Proxmox que
// sa machine faisait inventer un « switch non géré » entre le switch et
// l'hôte. Avec les adresses MAC des invités, elle passe sous son hôte.
func TestSchemaInviteRelieParMac(t *testing.T) {
	for _, avecMacs := range []bool{false, true} {
		b := nouveauBanc(t)
		b.machinesApprouvees(t, "proxmox", "dhcpdns01")
		b.metriquesSimulees(t, seriesNomsDifferents(avecMacs))
		ms, err := b.c.machines(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		q := &req{r: httptest.NewRequest(http.MethodGet, "/network-map", nil), t: b.h.maintenant()}
		p := b.c.construirePhysique(context.Background(), q, "", ms, nil, etatsAlertes{})
		h, vm := p.parCle["m:proxmox"], p.parCle["m:dhcpdns01"]
		if !avecMacs {
			// Assistant root d'avant le format 10 : le défaut constaté.
			if p.nonGeres != 1 {
				t.Errorf("sans les MAC : %d switch non géré, attendu 1 (cas d'origine)", p.nonGeres)
			}
			continue
		}
		if p.nonGeres != 0 {
			t.Errorf("avec les MAC : %d switch non géré inventé", p.nonGeres)
		}
		if h == nil || h.genre != genreHote || h.parent == nil || h.parent.nom != "USW-24" {
			t.Fatalf("proxmox : pas un hôte sous le switch (%+v)", h)
		}
		if vm == nil || vm.parent != h || vm.lien.deduit {
			t.Errorf("dhcpdns01 : pas rangé sous proxmox (%+v)", vm)
		}
		if tele := p.parCle["x:bc:24:11:00:00:21"]; tele == nil || tele.parent != h || tele.lien.deduit {
			t.Errorf("VM sans agent : pas rangée sous proxmox par sa MAC (%+v)", tele)
		}

		// Onglet Hébergement : la VM « dhcp-dns01 » est la machine dhcpdns01.
		hb := b.c.construireHebergement(context.Background(), q, "", ms)
		if inv := hb.invitDe["dhcpdns01"]; inv == nil || inv.nom != "dhcp-dns01" || inv.machine != "dhcpdns01" {
			t.Errorf("Hébergement : VM non reliée à sa machine (%+v)", inv)
		}
		for _, m := range hb.seules {
			if m.Nom == "dhcpdns01" {
				t.Error("Hébergement : dhcpdns01 encore listée seule")
			}
		}
	}
}

// machinesParMac : une adresse vue sur deux invités (VM clonée, migration)
// ou un invité dont les cartes mènent à deux machines ne relient rien.
func TestMachinesParMac(t *testing.T) {
	a := &invite{hote: "pve1", id: "100", macs: []string{"bc:24:11:00:00:01"}}
	b := &invite{hote: "pve2", id: "200", macs: []string{"bc:24:11:00:00:02"}}
	clone := &invite{hote: "pve2", id: "201", macs: []string{"bc:24:11:00:00:02"}}
	double := &invite{hote: "pve1", id: "101", macs: []string{"bc:24:11:00:00:03", "bc:24:11:00:00:04"}}
	hote := &invite{hote: "pve1", id: "102", macs: []string{"a8:a1:59:00:00:01"}}
	parc := map[string]string{
		"bc:24:11:00:00:01": "web", "bc:24:11:00:00:02": "dns",
		"bc:24:11:00:00:03": "x", "bc:24:11:00:00:04": "y", "a8:a1:59:00:00:01": "pve1",
	}
	got := machinesParMac([]*invite{a, b, clone, double, hote}, parc)
	if len(got) != 1 || got[a] != "web" {
		t.Errorf("obtenu %v, attendu seulement 100 → web", got)
	}
	if machinesParMac([]*invite{a}, nil) != nil {
		t.Error("sans MAC du parc : rien attendu")
	}
}

// Coût de la liaison par MAC (SPEC § 241) : 500 invités à 2 cartes, 500
// machines du parc.
func BenchmarkMachinesParMac(b *testing.B) {
	var invs []*invite
	parc := map[string]string{}
	for i := 0; i < 500; i++ {
		m1, m2 := sprintfMac(i, 1), sprintfMac(i, 2)
		invs = append(invs, &invite{hote: "pve", id: strconv.Itoa(100 + i), macs: []string{m1, m2}})
		parc[m1] = "vm" + strconv.Itoa(i)
	}
	b.ReportAllocs()
	for b.Loop() {
		machinesParMac(invs, parc)
	}
}

func sprintfMac(i, carte int) string {
	return fmt.Sprintf("bc:24:11:%02x:%02x:%02x", i>>8, i&0xff, carte)
}
