// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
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
