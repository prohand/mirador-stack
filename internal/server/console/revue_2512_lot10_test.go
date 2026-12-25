// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/ipam"
)

// Relecture du 25/12, lot 10 : schéma réseau. Données inventées.

func ss10(nom, inst string, v ...string) []string {
	return append([]string{"__name__", nom, "instance", inst}, v...)
}

// eqUniFi, clUniFi : un équipement du contrôleur, un client filaire.
func eqUniFi(nom, mac, genre string) serieTest {
	return serieTest{ss10("unpoller_device_info", "unifi", "name", nom, "mac", mac, "type", genre), constante(1)}
}

func lienUniFi(nom, mac, parent, port, genre string) serieTest {
	return serieTest{ss10("mirador_unifi_lien_info", "unifi", "name", nom, "mac", mac, "parent_mac", parent, "parent_port", port, "type", "filaire", "genre", genre), constante(1000)}
}

func voisinLLDP(inst, idx, chassis, nom, adresse string, caps float64) serieTest {
	return serieTest{ss10("mirador_topo_voisin_info", inst, "source", "lldp", "ifIndex", idx, "chassis", chassis, "port", "1", "nom", nom, "adresse", adresse), constante(caps)}
}

// physiqueTest : modèle de la vue physique avec ces séries.
func physiqueTest(t *testing.T, b *banc, d *ipam.Donnees, series ...serieTest) *physique {
	t.Helper()
	b.metriquesSimulees(t, series)
	ctx := context.Background()
	q := &req{r: httptest.NewRequest(http.MethodGet, "/network-map", nil), t: b.h.maintenant()}
	ms, err := b.c.machines(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return b.c.construirePhysique(ctx, q, "", ms, d, etatsAlertes{})
}

// nommes : appareils de ce nom ; decrire : tout le modèle, pour les échecs.
func (p *physique) nommes(nom string) (out []*appareilPhys) {
	for _, a := range p.appareils {
		if a.nom == nom {
			out = append(out, a)
		}
	}
	return out
}

func (p *physique) decrire() string {
	var l []string
	for _, a := range p.appareils {
		x := a.cle + " " + a.nom + " [" + a.genre + "] " + a.mac + " " + a.ip
		if a.parent != nil {
			x += " <- " + a.parent.cle
		}
		l = append(l, x)
	}
	return strings.Join(l, "\n")
}

func ligneIPAM(t *testing.T, b *banc, ip, mac, nom, machine string, vue time.Duration) {
	t.Helper()
	ts := b.h.maintenant().Add(-vue).Unix()
	if _, err := b.db.Exec(`INSERT INTO ipam_adresses(octets, mac, adresse, nom, machine, interface, site, sources, premiere, derniere) VALUES (?, ?, ?, ?, ?, '', '', 4, ?, ?)`,
		ipamOctets(ip), mac, ip, nom, machine, ts-3600, ts); err != nil {
		t.Fatal(err)
	}
}

func lireIPAM(t *testing.T, b *banc) *ipam.Donnees {
	t.Helper()
	ctx := context.Background()
	reg, _ := ipam.Lire(ctx, b.db)
	d, err := ipam.Charger(ctx, b.db, reg, b.h.maintenant())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// 41 : deux switchs UniFi de même nom, reliés l'un à l'autre : la page
// tombait en panne (500). 42 : ils restent deux.
func TestRevue2512SwitchsMemeNom(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "pc1")
	const a, c = "74:ac:b9:00:00:01", "74:ac:b9:00:00:02"
	p := physiqueTest(t, b, nil, eqUniFi("USW Flex Mini", a, "usw"), eqUniFi("USW Flex Mini", c, "usw"),
		lienUniFi("USW Flex Mini", c, a, "3", "equipement"),
		lienUniFi("imprimante", "00:de:ad:00:00:01", c, "4", "client"))
	if n := p.nommes("USW Flex Mini"); len(n) != 2 || p.lienEntre(n[0], n[1]) == nil {
		t.Errorf("deux switchs reliés attendus :\n%s", p.decrire())
	}
	if n := p.nommes("imprimante"); len(n) != 1 || n[0].parent == nil || n[0].parent.mac != c {
		t.Errorf("imprimante sur le second switch attendue :\n%s", p.decrire())
	}
	for _, vue := range []string{"physique", "debits"} {
		if code, _, _ := b.get(cl, "/network-map?vue="+vue); code != http.StatusOK {
			t.Errorf("vue %s : %d", vue, code)
		}
	}
}

// 41 : un appareil relié à lui-même (adresse de la même machine des deux
// côtés du lien, dans les branchements et dans la table des MAC).
func TestRevue2512LienVersSoi(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "sw")
	const a, c = "74:ac:b9:00:00:01", "74:ac:b9:00:00:02"
	p := physiqueTest(t, b, nil, eqUniFi("sw", a, "usw"),
		serieTest{ss10("mirador_adresse_info", "sw", "mac", c, "adresse", "192.168.35.4"), constante(1)},
		serieTest{ss10("mirador_adresse_info", "sw", "mac", a, "adresse", "192.168.35.4"), constante(1)},
		lienUniFi("sw", c, a, "3", "equipement"),
		serieTest{ss10("mirador_unifi_port_mac_info", "unifi", "name", "sw", "port_num", "5", "mac", c), constante(1)})
	if len(p.appareils) != 1 || len(p.liens) != 0 {
		t.Errorf("un seul appareil, sans lien, attendu :\n%s", p.decrire())
	}
}

// 42, séparation : mêmes noms, appareils différents.
func TestRevue2512MemeNomSepares(t *testing.T) {
	const sw = "74:ac:b9:00:00:01"
	base := eqUniFi("USW-24", sw, "usw")
	t.Run("deux raspberrypi", func(t *testing.T) {
		b := nouveauBanc(t)
		p := physiqueTest(t, b, nil, base, lienUniFi("raspberrypi", "dc:a6:32:00:00:01", sw, "3", "client"), lienUniFi("raspberrypi", "dc:a6:32:77:00:09", sw, "7", "client"))
		if n := p.nommes("raspberrypi"); len(n) != 2 || n[0].parent == nil || n[1].parent == nil {
			t.Errorf("deux appareils branchés attendus :\n%s", p.decrire())
		}
	})
	t.Run("machine du parc et homonyme", func(t *testing.T) {
		b := nouveauBanc(t)
		b.machinesApprouvees(t, "raspberrypi")
		// La machine du parc est celle du port 7 (adresse donnée par son
		// agent) ; l'autre, lue en premier, ne doit pas prendre sa place.
		p := physiqueTest(t, b, nil, base,
			serieTest{ss10("mirador_adresse_info", "raspberrypi", "mac", "dc:a6:32:77:00:09", "adresse", "192.168.35.9"), constante(1)},
			lienUniFi("raspberrypi", "dc:a6:32:00:00:01", sw, "3", "client"), lienUniFi("raspberrypi", "dc:a6:32:77:00:09", sw, "7", "client"))
		m := p.parCle["m:raspberrypi"]
		if n := p.nommes("raspberrypi"); len(n) != 2 || m == nil || m.lien == nil || m.lien.portA != "Port 7" {
			t.Errorf("machine du parc sur le port 7, homonyme à part, attendus :\n%s", p.decrire())
		}
	})
	t.Run("noms avec un point", func(t *testing.T) {
		b := nouveauBanc(t)
		b.machinesApprouvees(t, "Sw.salon", "Sw.bureau")
		const s, u = "74:ac:b9:00:00:11", "74:ac:b9:00:00:22"
		p := physiqueTest(t, b, nil, base, eqUniFi("Sw.salon", s, "usw"), eqUniFi("Sw.bureau", u, "usw"),
			eqUniFi("USW Flex 2.5G 5", "74:ac:b9:00:00:33", "usw"), eqUniFi("USW Flex 2.5G 8", "74:ac:b9:00:00:44", "usw"),
			lienUniFi("Sw.salon", s, sw, "1", "equipement"), lienUniFi("Sw.bureau", u, sw, "2", "equipement"))
		for _, m := range []string{"Sw.salon", "Sw.bureau"} {
			if a := p.parCle["m:"+m]; a == nil || a.parent == nil {
				t.Errorf("%s : machine du parc branchée attendue", m)
			}
		}
		if len(p.appareils) != 5 {
			t.Errorf("5 appareils attendus :\n%s", p.decrire())
		}
	})
	t.Run("voisins LLDP de même nom", func(t *testing.T) {
		b := nouveauBanc(t)
		b.machinesApprouvees(t, "coeur")
		p := physiqueTest(t, b, nil, serieTest{ss10("mirador_topo_equipement_info", "coeur", "chassis", "00:11:22:00:00:01", "nom", "coeur"), constante(1)},
			voisinLLDP("coeur", "1", "00:11:22:00:10:00", "switch", "", 1), voisinLLDP("coeur", "2", "00:11:22:00:20:00", "switch", "", 1))
		if n := p.nommes("switch"); len(n) != 2 {
			t.Errorf("deux switchs attendus :\n%s", p.decrire())
		}
	})
}

// 42, rapprochement gardé : un même appareil vu par plusieurs sources, avec
// des adresses MAC différentes, reste un seul appareil.
func TestRevue2512MemeNomReunis(t *testing.T) {
	const sw = "74:ac:b9:00:00:01"
	coeur := serieTest{ss10("mirador_topo_equipement_info", "coeur", "chassis", "00:11:22:00:00:01", "nom", "coeur"), constante(1)}
	un := func(t *testing.T, p *physique, nom string) {
		t.Helper()
		n := 0
		for _, a := range p.appareils {
			if cleNom(a.nom) == nom {
				n++
			}
		}
		if n != 1 {
			t.Errorf("un seul « %s » attendu :\n%s", nom, p.decrire())
		}
	}
	t.Run("LLDP et UniFi", func(t *testing.T) {
		b := nouveauBanc(t)
		b.machinesApprouvees(t, "coeur")
		p := physiqueTest(t, b, nil, coeur, eqUniFi("USW-24", sw, "usw"), voisinLLDP("coeur", "1", "74:ac:b9:55:00:07", "USW-24", "", 1))
		un(t, p, "usw-24")
	})
	t.Run("LLDP d'un serveur, une adresse par carte", func(t *testing.T) {
		b := nouveauBanc(t)
		b.machinesApprouvees(t, "coeur")
		p := physiqueTest(t, b, nil, coeur, voisinLLDP("coeur", "1", "00:11:33:00:00:01", "esxi1", "", 0), voisinLLDP("coeur", "2", "00:99:33:00:00:77", "esxi1.maison.fr", "", 0))
		un(t, p, "esxi1")
	})
	t.Run("client UniFi à deux cartes", func(t *testing.T) {
		b := nouveauBanc(t)
		p := physiqueTest(t, b, nil, eqUniFi("USW-24", sw, "usw"), lienUniFi("nas", "00:11:32:00:00:0f", sw, "3", "client"), lienUniFi("nas", "00:11:32:00:00:10", sw, "4", "client"))
		un(t, p, "nas")
	})
	t.Run("nom court, nom complet, sans MAC", func(t *testing.T) {
		b := nouveauBanc(t)
		b.machinesApprouvees(t, "coeur", "web")
		p := physiqueTest(t, b, nil, coeur, eqUniFi("USW-24", sw, "usw"),
			lienUniFi("web.maison.fr", "00:de:ad:00:00:01", sw, "3", "client"), voisinLLDP("coeur", "1", "web.local", "web.local", "", 0),
			lienUniFi("imprimante.local", "00:de:ad:00:00:02", sw, "4", "client"), voisinLLDP("coeur", "2", "x", "imprimante.lan", "", 0))
		un(t, p, "web")
		un(t, p, "imprimante")
	})
}

// 43 : l'adresse d'une ancienne machine, donnée depuis à un autre appareil.
func TestRevue2512AncienneAdresse(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "ancienne", "active")
	if _, err := b.db.Exec(`UPDATE machines SET derniere_ip = '192.168.35.4', vu_le = ? WHERE nom = 'ancienne'`, b.h.maintenant().Add(-240*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := b.db.Exec(`UPDATE machines SET derniere_ip = '192.168.35.5' WHERE nom = 'active'`); err != nil {
		t.Fatal(err)
	}
	ligneIPAM(t, b, "192.168.35.4", "00:aa:00:00:00:01", "", "ancienne", 240*time.Hour)
	ligneIPAM(t, b, "192.168.35.4", "74:ac:b9:00:00:01", "", "", 0)
	ligneIPAM(t, b, "192.168.35.5", "74:ac:b9:00:00:02", "", "", 0)
	p := physiqueTest(t, b, lireIPAM(t, b),
		serieTest{ss10("unpoller_device_info", "unifi", "name", "USW-24", "mac", "74:ac:b9:00:00:01", "ip", "192.168.35.4", "type", "usw"), constante(1)},
		serieTest{ss10("unpoller_device_info", "unifi", "name", "U6", "mac", "74:ac:b9:00:00:02", "ip", "192.168.35.5", "type", "uap"), constante(1)})
	if p.parCle["m:ancienne"] != nil || len(p.nommes("USW-24")) != 1 {
		t.Errorf("le switch est pris pour une ancienne machine :\n%s", p.decrire())
	}
	// L'autre sens : une machine toujours là garde son adresse.
	if a := p.parCle["m:active"]; a == nil || a.genre != genreBorne {
		t.Errorf("borne « active » non reconnue par son adresse :\n%s", p.decrire())
	}
}

// 84 : l'adresse montrée est la plus récente, IPv4 d'abord, et le nom d'une
// ancienne ligne n'est pas perdu.
func TestRevue2512LigneIPAMRecente(t *testing.T) {
	b := nouveauBanc(t)
	const m = "00:de:ad:00:00:01"
	ligneIPAM(t, b, "192.168.35.40", m, "", "", 0)
	ligneIPAM(t, b, "192.168.35.90", m, "imprimante", "", 48*time.Hour)
	ligneIPAM(t, b, "2001:db8::40", m, "", "", 0)
	p := physiqueTest(t, b, lireIPAM(t, b), eqUniFi("USW-24", "74:ac:b9:00:00:01", "usw"), lienUniFi("", m, "74:ac:b9:00:00:01", "3", "client"))
	if n := p.nommes("imprimante"); len(n) != 1 || n[0].ip != "192.168.35.40" {
		t.Errorf("imprimante en .40 attendue :\n%s", p.decrire())
	}
}

// 85 : un téléphone IP annonce aussi un switch (sa prise pour le poste) : il
// reste un téléphone et le poste est dessiné derrière lui.
func TestRevue2512TelephoneIP(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "sw", "pc1")
	p := physiqueTest(t, b, nil, serieTest{ss10("mirador_topo_equipement_info", "sw", "chassis", "00:11:22:00:00:01", "nom", "sw"), constante(1)},
		serieTest{ss10("mirador_topo_port_info", "sw", "ifIndex", "5", "ifName", "ge5", "type", "6"), constante(1)},
		serieTest{ss10("mirador_topo_port_macs", "sw", "ifIndex", "5"), constante(2)},
		serieTest{ss10("mirador_topo_mac_info", "sw", "ifIndex", "5", "mac", "00:04:f2:00:00:01"), constante(1)},
		serieTest{ss10("mirador_topo_mac_info", "sw", "ifIndex", "5", "mac", "00:de:ad:00:00:05"), constante(1)},
		serieTest{ss10("mirador_adresse_info", "pc1", "mac", "00:de:ad:00:00:05", "adresse", "192.168.35.50"), constante(1)},
		voisinLLDP("sw", "5", "00:04:f2:00:00:01", "tel-accueil", "", 9))
	n := p.nommes("tel-accueil")
	pc := p.parCle["m:pc1"]
	if len(n) != 1 || n[0].genre != genreTelephone || p.nonGeres != 0 || pc == nil || pc.parent != n[0] {
		t.Fatalf("téléphone sur le port 5, pc1 derrière, attendus :\n%s", p.decrire())
	}
	_, corps, _ := b.get(cl, "/network-map?vue=physique")
	if !strings.Contains(corps, ">tel-accueil<") || !strings.Contains(corps, ">pc1<") {
		t.Error("téléphone ou poste absent du dessin")
	}
}

// 86 : deux VM du même nom : la machine tourne dans celle qui est en marche.
// 87 : filtre par site, l'hôte dans un autre site : la machine reste montrée.
func TestRevue2512Hebergement(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "pve1", "pve2", "web", "docker1")
	if _, err := b.db.Exec(`UPDATE machines SET site = CASE nom WHEN 'web' THEN 'lyon' WHEN 'docker1' THEN 'lyon' ELSE 'paris' END`); err != nil {
		t.Fatal(err)
	}
	vm := func(hote, id, nom string, marche float64) []serieTest {
		return []serieTest{{ss10("mirador_pve_invite_info", hote, "id", id, "type", "qemu", "nom", nom, "noeud", hote), constante(1)},
			{ss10("mirador_pve_invite_en_marche", hote, "id", id, "type", "qemu"), constante(marche)}}
	}
	series := append(vm("pve1", "100", "web", 1), vm("pve2", "900", "web", 0)...)
	series = append(series, vm("pve1", "101", "docker1", 1)...)
	series = append(series, serieTest{ss10("node_docker_container_running", "docker1", "name", "gitea", "restart_policy", "always"), constante(1)})
	b.metriquesSimulees(t, series)
	ctx := context.Background()
	q := &req{r: httptest.NewRequest(http.MethodGet, "/network-map", nil), t: b.h.maintenant()}
	ms, _ := b.c.machines(ctx)
	h := b.c.construireHebergement(ctx, q, "", ms)
	if inv := h.invitDe["web"]; inv == nil || inv.id != "100" {
		t.Errorf("web : VM 100 (en marche) attendue, %+v", inv)
	}
	for _, x := range h.hotes {
		for _, inv := range x.invites {
			if inv.id == "900" && inv.machine != "" {
				t.Error("VM 900 arrêtée : encore reliée à la machine web")
			}
		}
	}
	h = b.c.construireHebergement(ctx, q, "lyon", ms)
	if len(h.seules) != 1 || h.seules[0].Nom != "web" || h.hotes["docker1"] == nil || len(h.hotes["docker1"].conteneurs) != 1 {
		t.Errorf("site lyon : web seule et docker1 avec son conteneur attendus, %+v %+v", h.seules, h.hotes)
	}
	_, corps, _ := b.get(cl, "/network-map?vue=hebergement&site=lyon&sel=m:web")
	if u := html.UnescapeString(corps); !strings.Contains(u, "VM 100 sur pve1") || !strings.Contains(corps, `href="/machines/pve1"`) {
		t.Error("volet de web : « Tourne sur » absent ou lien mort")
	}
}

// 89 : voisins LLDP sans nom, châssis qui n'est pas une MAC : un appareil
// par châssis.
func TestRevue2512VoisinsSansNom(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "sw")
	p := physiqueTest(t, b, nil, serieTest{ss10("mirador_topo_equipement_info", "sw", "chassis", "00:11:22:00:00:01", "nom", "sw"), constante(1)},
		voisinLLDP("sw", "1", "serie-0001", "", "", 1), voisinLLDP("sw", "2", "serie-0002", "", "", 1))
	if len(p.appareils) != 3 || len(p.nommes("serie-0001")) != 1 || len(p.nommes("serie-0002")) != 1 {
		t.Errorf("deux voisins attendus :\n%s", p.decrire())
	}
}

// 90 : plus de 15 machines sans branchement connu : la zone dit combien
// d'autres il y a.
func TestRevue2512ZoneCoupee(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	var noms []string
	for i := 1; i <= 20; i++ {
		noms = append(noms, fmt.Sprintf("seule%02d", i))
	}
	b.machinesApprouvees(t, append(noms, "sw", "a1")...)
	b.metriquesSimulees(t, []serieTest{eqUniFi("sw", "74:ac:b9:00:00:01", "usw"), lienUniFi("a1", "00:de:ad:00:00:01", "74:ac:b9:00:00:01", "3", "client")})
	_, corps, _ := b.get(cl, "/network-map?vue=physique")
	if !strings.Contains(corps, "BRANCHEMENT INCONNU (20)") || !strings.Contains(corps, ">seule14<") || strings.Contains(corps, ">seule15<") {
		t.Error("14 machines montrées sur 20 attendues")
	}
	if !strings.Contains(html.UnescapeString(corps), "+ 6 autres") {
		t.Error("« + 6 autres » absent")
	}
}

// 91 : équipement dont le collecteur est muet : état inconnu partout (volet,
// CSV, JSON, vues physique, logique et hébergement), pas « OK » ni « alerte ».
func TestRevue2512CollecteurMuet(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "sw-coeur", "sw-bureau", "pve1", "nas", "vps1", "col")
	b.metriquesSimulees(t, seriesVLANTest())
	vieux := b.h.maintenant().Add(-time.Hour).Unix()
	if _, err := b.db.Exec(`UPDATE machines SET vu_le = ?, type = CASE nom WHEN 'col' THEN 'collecteur' ELSE 'equipement' END WHERE nom IN ('sw-bureau', 'vps1', 'col')`, vieux); err != nil {
		t.Fatal(err)
	}
	if _, err := b.db.Exec(`INSERT INTO equipements_collecteur(machine_id, collecteur_id, rattache_le, rattache_par)
		SELECT e.id, c.id, 1, 'test' FROM machines e, machines c WHERE e.nom IN ('sw-bureau', 'vps1') AND c.nom = 'col'`); err != nil {
		t.Fatal(err)
	}
	b.ipamDonnees(t)
	ligneIPAM(t, b, "192.168.10.77", "00:11:22:00:00:02", "", "sw-bureau", 0)
	b.activerIpamTest(t, cl)
	const muet = "inconnu (collecteur muet)"
	for _, vue := range []string{"physique&sel=p:m:sw-bureau", "physique&sel=m:sw-bureau", "logique&sel=m:sw-bureau", "hebergement&sel=m:sw-bureau", "hebergement&sel=m:vps1"} {
		_, corps, _ := b.get(cl, "/network-map?vue="+vue)
		if !strings.Contains(html.UnescapeString(corps), muet) {
			t.Errorf("volet de %s : « %s » absent", vue, muet)
		}
		if !strings.Contains(corps, "releve-muet") {
			t.Errorf("dessin de %s : gris absent", vue)
		}
	}
	for _, vue := range []string{"physique", "logique", "hebergement"} {
		_, csv, _ := b.get(cl, "/network-map/export?vue="+vue+"&format=csv")
		vu := false
		for _, l := range strings.Split(csv, "\n") {
			if strings.Contains(l, "sw-bureau") && !strings.Contains(l, "cable") {
				if vu = true; !strings.Contains(l, "inconnu") {
					t.Errorf("CSV %s : %s", vue, l)
				}
				break
			}
		}
		if !vu {
			t.Errorf("CSV %s : sw-bureau absent", vue)
		}
		_, js, _ := b.get(cl, "/network-map/export?vue="+vue+"&format=json")
		if !strings.Contains(js, `"inconnu"`) {
			t.Errorf("JSON %s : état inconnu absent", vue)
		}
		_, dr, _ := b.get(cl, "/network-map/export?vue="+vue+"&format=drawio")
		if !strings.Contains(dr, "fillColor=#FFF4E5") {
			t.Errorf("draw.io %s : état inconnu absent", vue)
		}
	}
}

// 91 : un équipement au collecteur muet garde peut-être une alerte
// ancienne : elle ne le met pas en panne, et un invité en marche n'est pas
// dit « arrêté ».
func TestRevue2512GriseSansPanne(t *testing.T) {
	e := etatsAlertes{machines: map[string]int{"sw": 2, "ok": 2}, grises: map[string]bool{"sw": true}, invites: map[string]int{}}
	if c, _ := classeAdresse(ipam.Adresse{Machine: "sw"}, e); c != "releve-muet" {
		t.Errorf("adresse de sw : %q", c)
	}
	if c, _ := classeAdresse(ipam.Adresse{Machine: "ok"}, e); c != "panne" {
		t.Errorf("adresse de ok : %q", c)
	}
	if pt, cl := pointInvite(&invite{hote: "pve", id: "1", machine: "sw", enMarche: true}, e); pt != "gris" || cl != "" {
		t.Errorf("invité : %q %q", pt, cl)
	}
}
