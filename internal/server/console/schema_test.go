// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"html"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"testing"

	"mirador-stack/internal/i18n"
)

// activerIpamTest : IPAM activé par le formulaire des réglages.
func (b *banc) activerIpamTest(t *testing.T, cl *http.Client) {
	t.Helper()
	b.post(cl, "/settings/ipam", url.Values{"csrf": {b.csrf(cl, "/settings/ipam")}, "actif": {"1"}, "agents": {"1"}, "unifi": {"1"},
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
	if _, c, _ := b.get(cl, "/network-map?vue=logique"); !strings.Contains(c, "La vue logique a besoin de l&#39;IPAM") || !strings.Contains(c, `href="/settings/ipam"`) {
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
		v := url.Values{"csrf": {b.csrf(cl, "/settings/interface")}, "module_docker": {"1"}}
		if schema {
			v.Set("module_schema", "1")
		}
		if code, _, _ := b.post(cl, "/settings/interface/modules", v); code != http.StatusSeeOther {
			t.Fatalf("modules : %d", code)
		}
	}
	modules(false)
	code, corps, _ := b.get(cl, "/network-map?vue=hebergement&sel=m:pve1")
	if code != http.StatusNotFound || !strings.Contains(corps, "Le schéma réseau est désactivé") || !strings.Contains(corps, `href="/settings/interface#modules"`) {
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
