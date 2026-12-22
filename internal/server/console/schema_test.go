// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/auth"
)

// cocherIpam : IPAM activé, comme la case de Réglages › Fonctions.
func (b *banc) cocherIpam(t *testing.T) {
	t.Helper()
	q := &req{r: httptest.NewRequest(http.MethodPost, cheminFonctions, nil), u: auth.Utilisateur{Nom: "admin"}, t: b.h.maintenant()}
	if err := b.c.activerIpam(q, true); err != nil {
		t.Fatal(err)
	}
}

// activerIpamTest : IPAM activé, puis réglé par son formulaire.
func (b *banc) activerIpamTest(t *testing.T, cl *http.Client) {
	t.Helper()
	b.cocherIpam(t)
	b.post(cl, "/settings/ipam", url.Values{"csrf": {b.csrf(cl, "/settings/ipam")}, "agents": {"1"}, "unifi": {"1"},
		"libre_jours": {"30"}, "plein_pct": {"90"}, "historique_jours": {"365"}})
}

// Schéma réseau (SPEC § 214), vue logique : un cadre par sous-réseau avec
// ses adresses, adresses publiques à part, volet du sous-réseau et d'une
// machine ; sans IPAM, la page passe à la vue hébergement.
func TestSchemaReseauLogique(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "pve1", "vps1")
	b.ipamDonnees(t)

	// IPAM désactivé : vue hébergement d'office, la vue logique l'explique.
	code, corps, _ := b.get(cl, "/network-map")
	if code != http.StatusOK || !strings.Contains(corps, `class="actif" aria-current="page">Hébergement`) {
		t.Fatalf("sans IPAM : %d, vue hébergement attendue", code)
	}
	if !strings.Contains(corps, `href="/network-map"`) {
		t.Error("entrée « Schéma réseau » absente du menu")
	}
	if _, c, _ := b.get(cl, "/network-map?vue=logique"); !strings.Contains(c, "La vue logique a besoin de l&#39;IPAM") || !strings.Contains(c, `href="/settings/features#ipam"`) {
		t.Error("vue logique sans IPAM : message ou lien absent")
	}

	b.activerIpamTest(t, cl)
	code, corps, _ = b.get(cl, "/network-map")
	if code != http.StatusOK {
		t.Fatalf("vue logique : %d", code)
	}
	for _, attendu := range []string{
		`class="actif" aria-current="page">Logique (IP, VLAN)`,
		"eth0 de pve1", "192.168.10.0/24", // cadre du sous-réseau
		">pve1<", ">.1<", ">borne-salon<", ">inconnu<", // adresses
		"Adresses publiques", ">vps1<", // VPS hors sous-réseau
		`<svg class="sr-svg"`, "Cliquer sur un sous-réseau",
	} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("vue logique : %q absent", attendu)
		}
	}
	if strings.Contains(corps, "style=") {
		t.Error("style en ligne dans la page (CSP)")
	}
	// Conflit (deux MAC) : une seule puce pour l'adresse, en rouge.
	if n := strings.Count(corps, ">.60<"); n != 1 {
		t.Errorf("adresse en conflit dessinée %d fois", n)
	}
	if !strings.Contains(corps, `class="sr-puce conflit"`) {
		t.Error("adresse en conflit sans sa classe")
	}

	// Volet d'un sous-réseau.
	_, corps, _ = b.get(cl, "/network-map?vue=logique&sel="+url.QueryEscape("r:192.168.10.0/24"))
	if !strings.Contains(corps, "Ouvrir dans l&#39;IPAM") || !strings.Contains(corps, `class="sr-cadre choisi"`) || !strings.Contains(corps, "Machines du parc (1)") {
		t.Error("volet du sous-réseau : contenu attendu absent")
	}
	// Volet d'une machine.
	_, corps, _ = b.get(cl, "/network-map?vue=logique&sel=m:pve1")
	if !strings.Contains(corps, `href="/machines/pve1"`) || !strings.Contains(corps, "192.168.10.1") {
		t.Error("volet de la machine : lien ou adresse absent")
	}
	// Retour du 13/12 : un VPS d'un site garde le nom du site (pas « hors
	// site ») ; un réseau sans nom montre son préfixe une seule fois.
	if _, err := b.db.Exec(`UPDATE machines SET site = CASE nom WHEN 'vps1' THEN 'ovh' ELSE 'maison' END`); err != nil {
		t.Fatal(err)
	}
	if _, err := b.db.Exec(`UPDATE ipam_reseaux SET nom = '', site = 'maison'`); err != nil {
		t.Fatal(err)
	}
	_, corps, _ = b.get(cl, "/network-map?vue=logique")
	if !strings.Contains(corps, "SITE OVH") || strings.Contains(corps, "HORS SITE") || !strings.Contains(corps, "SITE MAISON") {
		t.Error("VPS d'un site : « SITE OVH » attendu, pas « HORS SITE »")
	}
	if n := strings.Count(corps, ">192.168.10.0/24</text>"); n != 1 {
		t.Errorf("réseau sans nom : préfixe écrit %d fois (attendu 1)", n)
	}
	// Page IPAM du réseau sans nom : le préfixe seul, invitation à nommer.
	_, corps, _ = b.get(cl, "/ipam/subnet?p="+url.QueryEscape("192.168.10.0/24"))
	if !strings.Contains(corps, "<code>192.168.10.0/24</code></h1>") || !strings.Contains(corps, "sans nom : en donner un ci-dessous") {
		t.Error("IPAM : réseau sans nom mal affiché")
	}
	_, corps, _ = b.get(cl, "/network-map?vue=logique&site=ovh")
	if !strings.Contains(corps, ">vps1<") || strings.Contains(corps, ">pve1<") {
		t.Error("site ovh : le VPS seul attendu")
	}
	// Sans site : toujours « hors site ».
	if _, err := b.db.Exec(`UPDATE machines SET site = '' WHERE nom = 'vps1'`); err != nil {
		t.Fatal(err)
	}
	if _, corps, _ = b.get(cl, "/network-map?vue=logique"); !strings.Contains(corps, "HORS SITE") {
		t.Error("VPS sans site : « HORS SITE » attendu")
	}
	// Valeurs inconnues : ignorées, page normale.
	for _, p := range []string{"?vue=autre", "?site=nulle-part", "?sel=" + strings.Repeat("x", 500), "?sel=m:absente", "?sel=r:10.0.0.0/8"} {
		if code, c, _ := b.get(cl, "/network-map"+p); code != http.StatusOK || !strings.Contains(c, "Cliquer sur un sous-réseau") {
			t.Errorf("%s : %d, page sans volet attendue", p, code)
		}
	}
}

// Vue hébergement : hôte Proxmox → VM → conteneurs de la machine qui tourne
// dans la VM (relié par le nom) ; VM arrêtée sans sauvegarde ; hôte Docker ;
// machines sans rien ; volet d'une VM ; « déplier » au-delà de 10 VM.
func TestSchemaReseauHebergement(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	pve := func(nom string, v ...string) []string {
		return append([]string{"__name__", nom, "instance", "pve1"}, v...)
	}
	ct := func(machine, nom string, v ...string) []string {
		return append([]string{"__name__", "node_docker_container_running", "instance", machine, "name", nom}, v...)
	}
	series := []serieTest{
		{pve("mirador_pve_invite_info", "id", "101", "type", "qemu", "nom", "Docker-1.maison.lan", "noeud", "pve1"), constante(1)},
		{pve("mirador_pve_invite_en_marche", "id", "101", "type", "qemu"), constante(1)},
		{pve("mirador_pve_invite_coeurs", "id", "101", "type", "qemu"), constante(4)},
		{pve("mirador_pve_invite_memoire_max_octets", "id", "101", "type", "qemu"), constante(8 << 30)},
		{pve("mirador_pve_invite_memoire_octets", "id", "101", "type", "qemu"), constante(6 << 30)},
		{pve("mirador_pve_invite_info", "id", "103", "type", "qemu", "nom", "win-test", "noeud", "pve1"), constante(1)},
		{pve("mirador_pve_invite_sans_sauvegarde", "id", "103", "type", "qemu", "nom", "win-test"), constante(1)},
		{pve("mirador_pve_invite_info", "id", "200", "type", "lxc", "nom", "dns-1", "noeud", "pve1"), constante(1)},
		{pve("mirador_pve_invite_en_marche", "id", "200", "type", "lxc"), constante(1)},
		{ct("docker-1", "traefik", "restart_policy", "always"), constante(1)},
		{ct("docker-1", "paperless", "restart_policy", "no"), constante(0)},
		{ct("backup", "minio", "restart_policy", "always"), constante(1)},
	}
	b.metriquesSimulees(t, series)
	b.machinesApprouvees(t, "pve1", "docker-1", "backup", "nas")

	code, corps, _ := b.get(cl, "/network-map?vue=hebergement")
	if code != http.StatusOK {
		t.Fatalf("vue hébergement : %d", code)
	}
	for _, attendu := range []string{
		">pve1<", "Proxmox · 2 VM · 1 LXC", // hôte
		">Docker-1.maison.lan<", "VM 101 · 4 vCPU", // VM reliée à docker-1
		"CONTENEURS (2)", ">traefik<", ">paperless<", // conteneurs de docker-1
		">win-test<", "arrêtée · sans sauvegarde", ">dns-1<", "LXC 200",
		">backup<", "Docker · 1 conteneur", ">minio<", // hôte Docker
		"SANS VM NI CONTENEUR (1)", ">nas<",
		`href="/network-map?sel=g%3Apve1%2F101&amp;vue=hebergement"`,
	} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("vue hébergement : %q absent", attendu)
		}
	}
	// docker-1 tourne dans la VM 101 : pas une seconde fois comme hôte.
	if strings.Contains(corps, "Docker · 2 conteneurs") {
		t.Error("docker-1 dessiné aussi comme hôte Docker")
	}
	// Chiffre « Sans sauvegarde ».
	i := strings.Index(corps, "Sans sauvegarde")
	if i < 0 || !strings.Contains(corps[i:min(len(corps), i+200)], ">1<") || !strings.Contains(corps[i:min(len(corps), i+300)], "win-test") {
		t.Error("chiffre « Sans sauvegarde » faux")
	}

	// Volet de la VM 101.
	_, corps, _ = b.get(cl, "/network-map?vue=hebergement&sel="+url.QueryEscape("g:pve1/101"))
	for _, attendu := range []string{"VM 101 sur pve1", "4 vCPU", "6,0 Go / 8,0 Go (75 %)", `href="/machines/docker-1"`, "Conteneurs (2)", "Ouvrir l&#39;hôte"} {
		if !strings.Contains(html.UnescapeString(corps), html.UnescapeString(attendu)) {
			t.Errorf("volet de la VM : %q absent", attendu)
		}
	}
	// Volet de l'hôte.
	_, corps, _ = b.get(cl, "/network-map?vue=hebergement&sel=m:pve1")
	if !strings.Contains(corps, "2 VM · 1 LXC") || !strings.Contains(corps, `href="/machines/pve1"`) {
		t.Error("volet de l'hôte : contenu attendu absent")
	}
}

// Au-delà de 10 VM : « + N autres », puis toutes avec « déplier ».
func TestSchemaReseauDeplier(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	var series []serieTest
	for i := 0; i < 14; i++ {
		id := int64(100 + i)
		series = append(series, serieTest{[]string{"__name__", "mirador_pve_invite_info", "instance", "pve1", "id", itoa(id), "type", "qemu", "nom", "vm" + itoa(id), "noeud", "pve1"}, constante(1)})
	}
	b.metriquesSimulees(t, series)
	b.machinesApprouvees(t, "pve1")
	_, corps, _ := b.get(cl, "/network-map?vue=hebergement")
	corps = html.UnescapeString(corps)
	if !strings.Contains(corps, "+ 5 autres") || strings.Contains(corps, ">vm113<") || !strings.Contains(corps, ">vm108<") {
		t.Error("au-delà de 10 VM : « + 5 autres » attendu (9 VM montrées)")
	}
	_, corps, _ = b.get(cl, "/network-map?vue=hebergement&deplier=pve1")
	corps = html.UnescapeString(corps)
	if strings.Contains(corps, "+ 5 autres") || !strings.Contains(corps, ">vm113<") {
		t.Error("déplier : toutes les VM attendues")
	}
}

// Petites fonctions du dessin.
func TestSchemaFonctions(t *testing.T) {
	if g := abreger("mirador-collector-du-garage", 10); g != "mirador-c…" {
		t.Errorf("abreger : %q", g)
	}
	if g := abreger("court", 10); g != "court" {
		t.Errorf("abreger court : %q", g)
	}
	for _, c := range []struct{ ip, p, fin string }{
		{"192.168.10.11", "192.168.10.0/24", ".11"},
		{"10.1.2.3", "10.1.0.0/16", ".2.3"},
		{"10.1.2.3", "10.0.0.0/8", "10.1.2.3"},
	} {
		if g := finAdresse(netip.MustParseAddr(c.ip), netip.MustParsePrefix(c.p)); g != c.fin {
			t.Errorf("finAdresse(%s, %s) = %q, %q attendu", c.ip, c.p, g, c.fin)
		}
	}
	if cleNom("Docker-1.maison.lan") != "docker-1" || cleNom(" PVE1 ") != "pve1" {
		t.Error("cleNom")
	}
	l := bus(100, 10, 30, 50, []float64{50, 150}, nil)
	if len(l) != 4 || l[1].D != "M50.0 30.0 H150.0" {
		t.Errorf("bus : %+v", l)
	}
}

// Module décoché (Réglages › Interface › Modules) : la page est coupée
// (404, message), l'entrée quitte le menu ; recochée, tout revient.
func TestSchemaReseauDesactive(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "pve1")
	modules := func(schema bool) {
		t.Helper()
		v := url.Values{"csrf": {b.csrf(cl, "/settings/features")}, "action": {"fonctions"}, "module_docker": {"1"}}
		if schema {
			v.Set("module_schema", "1")
		}
		if code, _, _ := b.post(cl, "/settings/features", v); code != http.StatusSeeOther {
			t.Fatalf("modules : %d", code)
		}
	}
	modules(false)
	code, corps, _ := b.get(cl, "/network-map?vue=hebergement&sel=m:pve1")
	if code != http.StatusNotFound || !strings.Contains(corps, "Le schéma réseau est désactivé") || !strings.Contains(corps, `href="/settings/features#schema"`) {
		t.Fatalf("module désactivé : %d, message attendu", code)
	}
	if strings.Contains(corps, "<svg class=\"sr-svg\"") || strings.Contains(corps, `href="/network-map"`) {
		t.Error("module désactivé : dessin ou entrée de menu encore là")
	}
	modules(true)
	if code, corps, _ = b.get(cl, "/network-map"); code != http.StatusOK || !strings.Contains(corps, `href="/network-map"`) {
		t.Errorf("module réactivé : %d", code)
	}
}

// Générique (SPEC § 214.4) : un hôte qui a des invités de deux plateformes
// et des conteneurs, un genre inconnu ; ordre VM, puis conteneurs système.
func TestSchemaHoteGenerique(t *testing.T) {
	q := &req{l: i18n.FR}
	x := &hoteSchema{
		invites: []*invite{
			{plateforme: "Proxmox", genre: "qemu"}, {plateforme: "Proxmox", genre: "lxc"}, {plateforme: "Proxmox", genre: "qemu"},
			{plateforme: "libvirt", genre: "vm"}, {plateforme: "libvirt", genre: "zone"},
		},
		conteneurs: []ligneConteneur{{Nom: "a"}, {Nom: "b"}},
	}
	if g := q.sousHote(x); g != "Proxmox + libvirt + Docker · 2 VM · 1 LXC · 1 VM · 1 ZONE · 2 conteneurs" {
		t.Errorf("sousHote : %q", g)
	}
	if g := basPlateformes([]string{"Proxmox", "Docker"}, map[string]int{"Proxmox": 1, "Docker": 2}); g != "1 Proxmox · 2 Docker" {
		t.Errorf("basPlateformes : %q", g)
	}
	if !genreConnu("lxc") || !genreConnu("vm") || genreConnu("") || genreConnu("zone") {
		t.Error("genreConnu")
	}
	if (&invite{genre: "ct"}).genreInfo().icone != "conteneur" || (&invite{genre: "zone"}).typeAffiche() != "ZONE" {
		t.Error("genreInfo")
	}
}

// seriesPhysiqueTest : réseau simulé de la vue physique (SPEC § 214.6) :
// deux switchs relevés en SNMP, un voisin LLDP, la table des MAC, un
// switch non géré déduit, une borne UniFi et ses clients Wi-Fi.
func seriesPhysiqueTest() []serieTest {
	s := func(nom, inst string, v ...string) []string {
		return append([]string{"__name__", nom, "instance", inst}, v...)
	}
	port := func(inst, idx, nom string) serieTest {
		return serieTest{s("mirador_topo_port_info", inst, "ifIndex", idx, "ifName", nom, "type", "6"), constante(1)}
	}
	mac := func(inst, idx, m string) serieTest {
		return serieTest{s("mirador_topo_mac_info", inst, "ifIndex", idx, "mac", m), constante(1)}
	}
	return []serieTest{
		// MAC des machines du parc (agents).
		{s("mirador_adresse_info", "pve1", "mac", "00:AA:BB:CC:DD:01", "adresse", "192.168.10.2"), constante(1)},
		{s("mirador_adresse_info", "nas", "mac", "00:aa:bb:cc:dd:02", "adresse", "192.168.10.3", "interface", "eth0", "principale", "1"), constante(1)},
		// sw-coeur : 5 ports.
		{s("mirador_topo_equipement_info", "sw-coeur", "chassis", "00:11:22:00:00:01", "nom", "sw-coeur"), constante(1)},
		port("sw-coeur", "1", "ge-0/0/1"), port("sw-coeur", "2", "ge-0/0/2"), port("sw-coeur", "3", "ge-0/0/3"),
		port("sw-coeur", "4", "ge-0/0/4"), port("sw-coeur", "5", "ge-0/0/5"),
		{s("ifHighSpeed", "sw-coeur", "ifIndex", "2"), constante(10000)},
		{s("ifHighSpeed", "sw-coeur", "ifIndex", "3"), constante(1000)},
		// LLDP : routeur sur le port 1, sw-bureau sur le port 2.
		{s("mirador_topo_voisin_info", "sw-coeur", "source", "lldp", "ifIndex", "1", "chassis", "aa:aa:aa:00:00:01", "port", "eth1", "nom", "routeur-fai", "adresse", "192.168.10.254"), constante(2)},
		{s("mirador_topo_voisin_info", "sw-coeur", "source", "lldp", "ifIndex", "2", "chassis", "00:11:22:00:00:02", "port", "1", "port_desc", "Port 1"), constante(1)},
		// Table des MAC : pve1 (et une VM) sur le port 3, deux appareils
		// sur le port 4 (switch non géré), une VM seule sur le port 5 ;
		// le port 2 (voisin LLDP) est ignoré.
		{s("mirador_topo_port_macs", "sw-coeur", "ifIndex", "2"), constante(20)},
		{s("mirador_topo_port_macs", "sw-coeur", "ifIndex", "3"), constante(2)},
		{s("mirador_topo_port_macs", "sw-coeur", "ifIndex", "4"), constante(2)},
		{s("mirador_topo_port_macs", "sw-coeur", "ifIndex", "5"), constante(1)},
		mac("sw-coeur", "2", "00:aa:bb:cc:dd:02"),
		mac("sw-coeur", "3", "00:aa:bb:cc:dd:01"), mac("sw-coeur", "3", "bc:24:11:00:00:01"),
		mac("sw-coeur", "4", "00:de:ad:00:00:01"), mac("sw-coeur", "4", "00:de:ad:00:00:02"),
		mac("sw-coeur", "5", "52:54:00:00:00:09"),
		// sw-bureau : nas sur le port 7.
		{s("mirador_topo_equipement_info", "sw-bureau", "chassis", "00:11:22:00:00:02", "nom", "sw-bureau"), constante(1)},
		port("sw-bureau", "1", "Port 1"), port("sw-bureau", "7", "Port 7"),
		{s("mirador_topo_port_macs", "sw-bureau", "ifIndex", "7"), constante(1)},
		mac("sw-bureau", "7", "00:aa:bb:cc:dd:02"),
		// UniFi : une borne branchée sur sw-bureau, deux clients Wi-Fi.
		{s("unpoller_device_info", "unifi", "name", "U6-Salon", "mac", "78:45:58:00:00:01", "ip", "192.168.10.5", "type", "uap"), constante(1)},
		{s("mirador_unifi_lien_info", "unifi", "name", "U6-Salon", "mac", "78:45:58:00:00:01", "parent_mac", "00:11:22:00:00:02", "parent_port", "8", "type", "filaire", "genre", "equipement"), constante(1000)},
		{s("mirador_unifi_lien_info", "unifi", "name", "tel-alice", "mac", "02:00:00:00:00:01", "parent_mac", "78:45:58:00:00:01", "type", "wifi", "genre", "client"), constante(0)},
		{s("mirador_unifi_lien_info", "unifi", "name", "tablette", "mac", "02:00:00:00:00:02", "parent_mac", "78:45:58:00:00:01", "type", "wifi", "genre", "client"), constante(0)},
	}
}

// Vue physique (SPEC § 214.6) : réseau simulé avec deux switchs relevés
// en SNMP, un voisin LLDP, la table des MAC, un switch non géré déduit,
// une borne UniFi et ses clients Wi-Fi.
func TestSchemaReseauPhysique(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "sw-coeur", "sw-bureau", "pve1", "nas", "vps1")

	// Sans aucune donnée de câblage : message et lien vers les collecteurs.
	_, corps, _ := b.get(cl, "/network-map?vue=physique")
	if !strings.Contains(corps, "Aucune donnée de câblage") || !strings.Contains(corps, `href="/machines?type=collecteur"`) {
		t.Error("vue physique vide : message ou lien absent")
	}

	series := seriesPhysiqueTest()
	b.metriquesSimulees(t, series)

	code, corps, _ := b.get(cl, "/network-map?vue=physique")
	if code != http.StatusOK {
		t.Fatalf("vue physique : %d", code)
	}
	for _, attendu := range []string{
		`class="actif" aria-current="page">Physique (câbles, ports)`,
		">routeur-fai<", ">sw-coeur<", ">sw-bureau<", ">pve1<", ">nas<", ">U6-Salon<",
		">Switch non géré<", "2 clients Wi-Fi", "Internet",
		"SNMP 2 · UniFi 1", // équipements relevés
		"BRANCHEMENT INCONNU (1)", ">vps1<",
		`class="sr-lien deduit"`,
	} {
		if !strings.Contains(html.UnescapeString(corps), html.UnescapeString(attendu)) {
			t.Errorf("vue physique : %q absent", attendu)
		}
	}
	if strings.Contains(corps, "style=") {
		t.Error("style en ligne dans la page (CSP)")
	}
	// Le nas est sur sw-bureau (port 7), pas sur le port 2 de sw-coeur.
	_, corps, _ = b.get(cl, "/network-map?vue=physique&sel=m:nas")
	u := html.UnescapeString(corps)
	for _, attendu := range []string{"Branché sur", "sw-bureau · Port 7", "table des MAC du switch", "00:aa:bb:cc:dd:02", `href="/machines/nas"`} {
		if !strings.Contains(u, attendu) {
			t.Errorf("volet du nas : %q absent", attendu)
		}
	}
	// pve1 : port 3, 1 Gbit/s ; la MAC virtuelle n'en fait pas un switch non géré.
	_, corps, _ = b.get(cl, "/network-map?vue=physique&sel=m:pve1")
	if u := html.UnescapeString(corps); !strings.Contains(u, "sw-coeur · ge-0/0/3 · 1 Gbit/s") {
		t.Error("volet de pve1 : branchement attendu absent")
	}
	// sw-bureau : relié en LLDP, port distant, liste des appareils.
	_, corps, _ = b.get(cl, "/network-map?vue=physique&sel=m:sw-bureau")
	u = html.UnescapeString(corps)
	for _, attendu := range []string{"sw-coeur · ge-0/0/2 · 10 Gbit/s", "Son port", "Port 1", "LLDP", "Branchés dessus (2)", "U6-Salon", "nas"} {
		if !strings.Contains(u, attendu) {
			t.Errorf("volet de sw-bureau : %q absent", attendu)
		}
	}
	// Borne : ses clients Wi-Fi.
	_, corps, _ = b.get(cl, "/network-map?vue=physique&sel="+url.QueryEscape("p:u:78:45:58:00:00:01"))
	u = html.UnescapeString(corps)
	for _, attendu := range []string{"Clients Wi-Fi (2)", "tel-alice", "tablette", "sw-bureau · Port 8"} {
		if !strings.Contains(u, attendu) {
			t.Errorf("volet de la borne : %q absent", attendu)
		}
	}
	// Switch non géré : déduit, deux appareils dessous.
	_, corps, _ = b.get(cl, "/network-map?vue=physique&sel="+url.QueryEscape("p:ng:sw-coeur/4"))
	u = html.UnescapeString(corps)
	for _, attendu := range []string{"Switch non géré", "déduit", "Branchés dessus (2)", "00:de:ad:00:00:01"} {
		if !strings.Contains(u, attendu) {
			t.Errorf("volet du switch non géré : %q absent", attendu)
		}
	}

	// Alerte « LienPlusLent » sur le port de pve1 : lien en orange, compté.
	ms, err := b.c.machines(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	q := &req{r: httptest.NewRequest(http.MethodGet, "/network-map", nil), t: b.h.maintenant()}
	etats := etatsAlertes{liensLents: map[string]bool{"sw-coeur\x00ge-0/0/3": true}}
	p := b.c.construirePhysique(context.Background(), q, "", ms, nil, etats)
	if a := p.parCle["m:pve1"]; p.lents != 1 || a == nil || a.lien == nil || !a.lien.lent || classeLien(a.lien) != "lent" {
		t.Errorf("lien lent de pve1 non marqué (%d)", p.lents)
	}
	// Filtre de site : aucune machine du site « paris », rien ne reste.
	if p := b.c.construirePhysique(context.Background(), q, "paris", ms, nil, etats); len(p.racines) != 0 || len(p.sansLien) != 0 {
		t.Errorf("filtre de site : %d racines, %d sans lien", len(p.racines), len(p.sansLien))
	}
}

// Fonctions de la vue physique : MAC virtuelles, genres, ports, liens.
func TestSchemaPhysiqueFonctions(t *testing.T) {
	for m, v := range map[string]bool{
		"BC:24:11:aa:bb:cc": true, "52:54:00:01:02:03": true, "02:00:00:00:00:01": true, // Proxmox, QEMU, locale
		"00:11:22:33:44:55": false, "78:45:58:00:00:01": false,
	} {
		if macVirtuelle(macNorm(m)) != v {
			t.Errorf("macVirtuelle(%s) != %v", m, v)
		}
	}
	if macNorm("00-AA-bb-CC-dd-01") != "00:aa:bb:cc:dd:01" || macNorm("pas une mac") != "" {
		t.Error("macNorm")
	}
	for caps, g := range map[int]string{2: genreRouteur, 1: genreSwitch, 3: genreRouteur, 4: genreBorne, 8: genreTelephone, 0: genreInconnu} {
		if genreCaps(caps) != g {
			t.Errorf("genreCaps(%d) = %s, attendu %s", caps, genreCaps(caps), g)
		}
	}
	if numeroPort("ge-0/0/12") != 12 || numeroPort("Port 3") != 3 {
		t.Error("numeroPort")
	}
	for l, c := range map[*lienPhys]string{
		{}: "", {deduit: true}: "deduit", {wifi: true}: "wifi", {lent: true, deduit: true}: "deduit lent",
	} {
		if classeLien(l) != c {
			t.Errorf("classeLien = %q, attendu %q", classeLien(l), c)
		}
	}
}

func TestPortCourt(t *testing.T) {
	for e, a := range map[string]string{"Port 12": "p12", "GigabitEthernet1/0/4": "Gi1/0/4", "TenGigabitEthernet1/1/1": "Te1/1/1",
		"gigabitEthernet 1/0/3": "Gi1/0/3", "Ethernet1/2": "Eth1/2", "ge-0/0/4": "ge-0/0/4", "eth0": "eth0"} {
		if g := portCourt(e); g != a {
			t.Errorf("portCourt(%q) = %q, attendu %q", e, g, a)
		}
	}
}

// compteurOctets : compteur d'octets qui monte de mbps Mbit/s (un point
// toutes les 30 s).
func compteurOctets(mbps float64) func(int) float64 {
	return func(k int) float64 { return float64(k) * mbps * 1e6 / 8 * 30 }
}

// Onglet « Débits (direct) » (SPEC § 214.7) : même réseau que la vue
// physique, compteurs SNMP, UniFi et des agents, WAN du routeur.
func TestSchemaReseauDebits(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "sw-coeur", "sw-bureau", "pve1", "nas", "vps1", "routeur-fai")
	s := func(nom, inst string, v ...string) []string {
		return append([]string{"__name__", nom, "instance", inst}, v...)
	}
	snmp := func(nom, idx string, mbps float64) serieTest {
		return serieTest{s(nom, "sw-coeur", "ifIndex", idx, "job", "snmp"), compteurOctets(mbps)}
	}
	series := append(seriesPhysiqueTest(),
		// sw-coeur : pve1 (port 3), sw-bureau (port 2), switch non géré (port 4, 1 G).
		snmp("ifHCOutOctets", "3", 312), snmp("ifHCInOctets", "3", 41),
		snmp("ifHCOutOctets", "2", 48), snmp("ifHCInOctets", "2", 6),
		snmp("ifHCOutOctets", "4", 870), snmp("ifHCInOctets", "4", 25),
		serieTest{s("ifHighSpeed", "sw-coeur", "ifIndex", "4"), constante(1000)},
		// UniFi : port 8 vers la borne (1 G).
		serieTest{s("unpoller_device_port_transmit_bytes_total", "unifi", "name", "sw-bureau", "port_num", "8"), compteurOctets(610)},
		serieTest{s("unpoller_device_port_receive_bytes_total", "unifi", "name", "sw-bureau", "port_num", "8"), compteurOctets(20)},
		// nas : sans compteur de switch, sa carte (agent).
		serieTest{s("node_network_receive_bytes_total", "nas", "device", "eth0"), compteurOctets(45)},
		serieTest{s("node_network_transmit_bytes_total", "nas", "device", "eth0"), compteurOctets(4)},
		serieTest{s("node_network_receive_bytes_total", "nas", "device", "docker0"), compteurOctets(900)},
		// Routeur à agent : WAN sur igb0 (1 Gbit/s).
		serieTest{s("mirador_adresse_info", "routeur-fai", "interface", "igb0", "adresse", "203.0.113.7", "principale", "1"), constante(1)},
		serieTest{s("mirador_adresse_info", "routeur-fai", "interface", "igb1", "adresse", "192.168.10.254", "principale", "0"), constante(1)},
		serieTest{s("node_network_receive_bytes_total", "routeur-fai", "device", "igb0"), compteurOctets(86)},
		serieTest{s("node_network_transmit_bytes_total", "routeur-fai", "device", "igb0"), compteurOctets(12)},
		serieTest{s("node_network_receive_bytes_total", "routeur-fai", "device", "igb1"), compteurOctets(500)},
		serieTest{s("node_network_speed_bytes", "routeur-fai", "device", "igb0"), constante(125e6)},
	)
	b.metriquesSimulees(t, series)

	code, corps, _ := b.get(cl, "/network-map?vue=debits")
	if code != http.StatusOK {
		t.Fatalf("onglet Débits : %d", code)
	}
	u := html.UnescapeString(corps)
	for _, attendu := range []string{
		`class="actif" aria-current="page">Débits (direct)`,
		"WAN ↓ 86 M ↑ 12 M · 9 %", "WAN de routeur-fai · 9 % de 1 Gbit/s", // Internet
		">↓ 312 M ↑ 41 M<",                 // pve1 : débit à la place du port
		"ge-0/0/2 → p1 · ↓ 48 M ↑ 6 M",     // lien entre switchs
		"ge-0/0/4 · ↓ 870 M ↑ 25 M · 87 %", // switch non géré saturé
		"p8 · ↓ 610 M ↑ 20 M · 61 %",       // borne UniFi chargée
		// Couleur selon l'occupation, épaisseur selon la vitesse (SPEC § 254.2).
		`class="sr-lien deduit occ-r v1g"`, `class="sr-lien occ-o v1g"`, `class="sr-lien occ-v`,
		">↓ 45 M ↑ 4 M<", // nas par sa carte (docker0 ignorée)
		"Liens saturés", "Liens chargés", "Plus gros débit",
		"Liens les plus chargés", // volet sans choix
		`data-cible="#sr-direct"`, `data-duree-max="900"`, "Débits en direct",
	} {
		if !strings.Contains(u, attendu) {
			t.Errorf("onglet Débits : %q absent", attendu)
		}
	}
	if strings.Contains(corps, "style=") {
		t.Error("style en ligne dans la page (CSP)")
	}
	// Liste du volet : le plus chargé d'abord.
	if i, j := strings.Index(u, ">Switch non géré</a>"), strings.Index(u, ">U6-Salon</a>"); i < 0 || j < 0 || i > j {
		t.Error("liens les plus chargés : ordre faux")
	}
	// Volet du nas : débit, courbe de la dernière heure.
	_, corps, _ = b.get(cl, "/network-map?vue=debits&sel=m:nas")
	u = html.UnescapeString(corps)
	for _, attendu := range []string{"↓ 45 Mbit/s ↑ 4 Mbit/s", `<svg class="sr-courbe"`, `<polyline class="bas"`, "Dernière heure", `href="/bandwidth"`} {
		if !strings.Contains(u, attendu) {
			t.Errorf("volet du nas : %q absent", attendu)
		}
	}
	// Volet du switch non géré : 87 % du lien, seuil en pointillés.
	_, corps, _ = b.get(cl, "/network-map?vue=debits&sel="+url.QueryEscape("p:ng:sw-coeur/4"))
	if u := html.UnescapeString(corps); !strings.Contains(u, "87 % du lien") || !strings.Contains(u, `<line class="seuil"`) {
		t.Error("volet du switch non géré : occupation ou seuil absent")
	}
	// Direct arrêté : pas de rechargement, lien pour reprendre ; les liens
	// gardent l'arrêt.
	_, corps, _ = b.get(cl, "/network-map?vue=debits&direct=0")
	if strings.Contains(corps, "recharge-page.js") || !strings.Contains(corps, "Reprendre le direct") || !strings.Contains(corps, "direct=0&amp;sel=") {
		t.Error("direct arrêté : script présent ou liens faux")
	}
	// La vue physique ne lit ni ne montre aucun débit.
	_, corps, _ = b.get(cl, "/network-map?vue=physique")
	if strings.Contains(corps, "occ-") || strings.Contains(corps, "recharge-page.js") || strings.Contains(corps, "↓") {
		t.Error("vue physique : débits montrés")
	}
}

func TestDebitsFonctions(t *testing.T) {
	q := &req{l: i18n.FR}
	for v, a := range map[float64]string{312e6: "312 M", 1.24e9: "1,2 G", 4e5: "0,4 M", 1e3: "0 M", 10e9: "10 G"} {
		if g := q.debitCourt(v); g != a {
			t.Errorf("debitCourt(%v) = %q, attendu %q", v, g, a)
		}
	}
	for o, n := range map[float64]string{-1: "", 0.1: "occ-v", 0.5: "occ-o", 0.79: "occ-o", 0.8: "occ-r", 1.2: "occ-r"} {
		if niveauOcc(o) != n {
			t.Errorf("niveauOcc(%v) = %q", o, niveauOcc(o))
		}
	}
	if g := q.fleches(86e6, 12e6); g != "↓ 86 M ↑ 12 M" {
		t.Errorf("fleches : %q", g)
	}
	if pctOcc(0.866) != "87 %" || pastilleOcc(0.9) != "erreur" || pastilleOcc(0.6) != "attention" || pastilleOcc(0.1) != "ok" {
		t.Error("pctOcc / pastilleOcc")
	}
	w := wanDebits{bas: 86e6, haut: 12e6, vitesse: 1000, ok: true}
	if o := w.occupation(); o < 0.0859 || o > 0.0861 {
		t.Errorf("occupation WAN : %v", o)
	}
	if (wanDebits{bas: 1, ok: true}).occupation() != -1 || (wanDebits{vitesse: 1000}).occupation() != -1 {
		t.Error("occupation sans vitesse ou sans mesure : -1 attendu")
	}
	if f := filtreInstances([]string{"a.b", "c|d"}); f != `"a\\.b|c\\|d"` {
		t.Errorf("filtreInstances : %s", f)
	}
}

// Tout s'adapte aux sites et au parc (SPEC § 214.8) : onglets sans
// données cachés, un cadre par site, cases seulement si utiles ; ESXi et
// Hyper-V au format commun mirador_invite_*.
func TestSchemaAdapteSitesEtParc(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	inv := func(nom, inst string, v ...string) []string {
		return append([]string{"__name__", nom, "instance", inst}, v...)
	}
	b.metriquesSimulees(t, []serieTest{
		{inv("mirador_pve_invite_info", "pve-a", "id", "101", "type", "qemu", "nom", "web", "noeud", "pve-a"), constante(1)},
		{inv("mirador_pve_invite_en_marche", "pve-a", "id", "101", "type", "qemu"), constante(1)},
		{inv("mirador_invite_info", "esxi-a", "plateforme", "esxi", "id", "12", "type", "vm", "nom", "sql", "systeme", "Debian", "outils", "anciens"), constante(1)},
		{inv("mirador_invite_en_marche", "esxi-a", "id", "12"), constante(1)},
		{inv("mirador_invite_cpu_ratio", "esxi-a", "id", "12"), constante(0.25)},
		{inv("mirador_invite_instantanes", "esxi-a", "id", "12"), constante(2)},
		{inv("mirador_invite_instantane_plus_ancien_horodatage", "esxi-a", "id", "12"), constante(float64(b.h.maintenant().Add(-12 * 24 * time.Hour).Unix()))},
		{inv("mirador_vsphere_hote_cpu_ratio", "esxi-a", "hote", "esxi-a.lan"), constante(0.4)},
		{inv("mirador_vsphere_hote_memoire_octets", "esxi-a", "hote", "esxi-a.lan"), constante(32 << 30)},
		{inv("mirador_vsphere_hote_memoire_max_octets", "esxi-a", "hote", "esxi-a.lan"), constante(64 << 30)},
		{inv("mirador_vsphere_banque_octets", "esxi-a", "banque", "datastore1", "genre", "VMFS"), constante(1e12)},
		{inv("mirador_vsphere_banque_libre_octets", "esxi-a", "banque", "datastore1", "genre", "VMFS"), constante(5e10)},
		{inv("mirador_vsphere_banque_accessible", "esxi-a", "banque", "datastore1"), constante(1)},
		{inv("mirador_hyperv_releve_erreur", "hv-c", "motif", "droits"), constante(1.8e9)},
		{inv("mirador_invite_info", "hv-b", "plateforme", "hyperv", "id", "6f3c2a1e-8b4d-4e2a-9c1f-0a1b2c3d4e5f", "type", "vm", "nom", "dc", "systeme", "Windows Server 2022", "outils", "ok"), constante(1)},
		{inv("mirador_invite_en_marche", "hv-b", "id", "6f3c2a1e-8b4d-4e2a-9c1f-0a1b2c3d4e5f"), constante(1)},
		{inv("mirador_invite_coeurs", "hv-b", "id", "6f3c2a1e-8b4d-4e2a-9c1f-0a1b2c3d4e5f"), constante(2)},
		{inv("node_docker_container_running", "docker-b", "name", "traefik", "restart_policy", "always"), constante(1)},
	})
	b.machinesApprouvees(t, "pve-a", "hv-b", "docker-b", "nas")
	if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, type, cree_le, vu_le) VALUES ('esxi-a', 'approuvee', 'equipement', 1, ?)`, b.h.maintenant().Unix()); err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{
		`UPDATE machines SET site = 'alpha' WHERE nom IN ('pve-a', 'esxi-a')`,
		`UPDATE machines SET site = 'beta' WHERE nom IN ('hv-b', 'docker-b')`,
	} {
		if _, err := b.c.db.Exec(r); err != nil {
			t.Fatal(err)
		}
	}
	// Sans vue demandée : la seule vue qui a des données (pas d'IPAM, pas
	// de câblage relevé), et seulement son onglet.
	_, corps, _ := b.get(cl, "/network-map")
	for _, attendu := range []string{
		"SITE ALPHA · 2 HÔTES", "SITE BETA · 2 HÔTES", "SANS SITE", ">nas<",
		"ESXi · 1 VM · vSphere", "Hyper-V · 1 VM", "VM · 2 vCPU", // GUID masqué
		"sur 2 sites", "Sans sauvegarde", "2 VM non suivie",
	} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("tous les sites : %q absent", attendu)
		}
	}
	for _, absent := range []string{"Logique (IP, VLAN)", "Physique (câbles, ports)", "Débits (direct)", "VM 6f3c"} {
		if strings.Contains(corps, absent) {
			t.Errorf("tous les sites : %q présent", absent)
		}
	}
	// Site beta : pas de Proxmox → pas de case « Sans sauvegarde » ; VM
	// seules → titre « VM » ; pas de cadre de site.
	_, corps, _ = b.get(cl, "/network-map?vue=hebergement&site=beta")
	for _, attendu := range []string{">VM<", "Conteneurs", ">dc<", ">traefik<"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("site beta : %q absent", attendu)
		}
	}
	for _, absent := range []string{"Sans sauvegarde", "VM et LXC", "SITE BETA", ">sql<"} {
		if strings.Contains(corps, absent) {
			t.Errorf("site beta : %q présent", absent)
		}
	}
	// Volet d'une VM ESXi : système, outils à mettre à jour, sauvegarde
	// non suivie.
	_, corps, _ = b.get(cl, "/network-map?vue=hebergement&sel=g%3Aesxi-a%2F12")
	for _, attendu := range []string{"VM 12 sur esxi-a · ESXi", "Debian", "à mettre à jour", "non suivie par mirador",
		"25 %", "Instantanés", "2 · le plus ancien il y a 12 j", "à supprimer"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("volet ESXi : %q absent", attendu)
		}
	}
	// Volet de l'hôte ESXi : processeur, mémoire, banques de données.
	_, corps, _ = b.get(cl, "/network-map?vue=hebergement&sel=m%3Aesxi-a")
	for _, attendu := range []string{"Processeur hôte", "40 %", "Mémoire hôte", "(50 %)", "Banques de données (1)", "datastore1", "95 %", "presque pleine"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("volet hôte ESXi : %q absent", attendu)
		}
	}
	// Hôte Hyper-V que l'agent n'a pas le droit de lire : dit dans son volet.
	b.machinesApprouvees(t, "hv-c")
	_, corps, _ = b.get(cl, "/network-map?vue=hebergement&sel=m%3Ahv-c")
	if !strings.Contains(corps, "droits à donner au compte de l&#39;agent") && !strings.Contains(corps, "droits à donner au compte de l'agent") {
		t.Error("Hyper-V sans droits non signalé")
	}
}

// TestSchemaHyperviseursLinux : libvirt/KVM, Incus, nspawn (format commun
// mirador_invite_*) et Podman (API compatible Docker), SPEC § 214.10.
func TestSchemaHyperviseursLinux(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	inv := func(nom, inst string, v ...string) []string {
		return append([]string{"__name__", nom, "instance", inst}, v...)
	}
	b.metriquesSimulees(t, []serieTest{
		{inv("mirador_invite_info", "kvm-a", "plateforme", "libvirt", "id", "web", "type", "vm", "nom", "web", "systeme", "debian 12", "outils", ""), constante(1)},
		{inv("mirador_invite_en_marche", "kvm-a", "id", "web"), constante(1)},
		{inv("mirador_invite_coeurs", "kvm-a", "id", "web"), constante(2)},
		{inv("mirador_invite_cpu_ratio", "kvm-a", "id", "web"), constante(0.3)},
		{inv("mirador_invite_instantanes", "kvm-a", "id", "web"), constante(1)},
		{inv("mirador_invite_instantane_plus_ancien_horodatage", "kvm-a", "id", "web"), constante(float64(b.h.maintenant().Add(-9 * 24 * time.Hour).Unix()))},
		{inv("mirador_invite_info", "kvm-a", "plateforme", "libvirt", "id", "win11", "type", "vm", "nom", "win11", "systeme", "", "outils", ""), constante(1)},
		{inv("mirador_invite_en_marche", "kvm-a", "id", "win11"), constante(0)},
		{inv("mirador_invite_info", "kvm-a", "plateforme", "nspawn", "id", "deb", "type", "ct", "nom", "deb", "systeme", "", "outils", ""), constante(1)},
		{inv("mirador_invite_en_marche", "kvm-a", "id", "deb"), constante(1)},
		{inv("mirador_invite_info", "incus-a", "plateforme", "incus", "id", "labo/db", "type", "ct", "nom", "db", "systeme", "Debian bookworm", "outils", ""), constante(1)},
		{inv("mirador_invite_en_marche", "incus-a", "id", "labo/db"), constante(1)},
		{inv("node_docker_container_running", "pod-a", "name", "web", "restart_policy", "always"), constante(1)},
		{inv("mirador_conteneurs_moteur_info", "pod-a", "moteur", "podman", "version", "4.3.1"), constante(1)},
		{inv("node_docker_container_running", "docker-a", "name", "traefik", "restart_policy", "always"), constante(1)},
		{inv("mirador_conteneurs_moteur_info", "docker-a", "moteur", "docker", "version", "27.1"), constante(1)},
	})
	b.machinesApprouvees(t, "kvm-a", "incus-a", "pod-a", "docker-a")
	_, corps, _ := b.get(cl, "/network-map?vue=hebergement")
	corps = html.UnescapeString(corps) // « + » est écrit &#43;
	for _, attendu := range []string{
		"1 KVM · 1 nspawn · 1 Incus · 1 Docker · 1 Podman", "KVM + nspawn · 2 VM · 1 CT", "Incus · 1 CT", "Podman · 1 conteneur", "Docker · 1 conteneur",
		">web<", ">win11<", ">deb<", ">db<",
	} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("hébergement : %q absent", attendu)
		}
	}
	// Le nom n'est pas répété comme numéro (« VM web »).
	if strings.Contains(corps, "VM web") || strings.Contains(corps, "CT labo/db") {
		t.Error("identifiant = nom affiché deux fois")
	}
	// Volet d'une VM KVM : processeur, instantané ancien ; d'un conteneur
	// Incus d'un projet (identifiant avec « / »).
	_, corps, _ = b.get(cl, "/network-map?vue=hebergement&sel=g%3Akvm-a%2Fweb")
	for _, attendu := range []string{"VM sur kvm-a · KVM", "debian 12", "30 %", "Instantanés", "le plus ancien il y a 9 j", "à supprimer"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("volet KVM : %q absent", attendu)
		}
	}
	_, corps, _ = b.get(cl, "/network-map?vue=hebergement&sel=g%3Aincus-a%2Flabo%2Fdb")
	for _, attendu := range []string{"CT sur incus-a · Incus", "Debian bookworm"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("volet Incus : %q absent", attendu)
		}
	}
}
