// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
)

// Coût de la page Schéma réseau (SPEC § 214) sur un grand parc : 200
// machines, IPAM de 20 sous-réseaux et 2 000 adresses, 5 hôtes Proxmox de
// 20 invités, 300 conteneurs, 10 switchs SNMP de 48 ports (vue physique). Page entière (HTTP), avec le cache des
// requêtes vidé à chaque fois (pire cas) puis gardé (cas courant : 20 s).
// Lancé à la main : MIRADOR_MESURE=1.
func TestCoutSchemaReseau(t *testing.T) {
	if os.Getenv("MIRADOR_MESURE") == "" {
		t.Skip("mesure : MIRADOR_MESURE=1")
	}
	bc := nouveauBanc(t)
	cl, _ := bc.premierAdmin("admin", mdpAdmin)
	bc.activerIpamTest(t, cl)
	ts := bc.h.maintenant().Unix()
	var noms []string
	for i := 0; i < 200; i++ {
		noms = append(noms, fmt.Sprintf("m%03d", i))
	}
	bc.machinesApprouvees(t, noms...)
	// IPAM : 20 sous-réseaux, 100 adresses chacun, les 200 machines dedans.
	tx, _ := bc.db.Begin()
	for r := 0; r < 20; r++ {
		p := netip.MustParsePrefix(fmt.Sprintf("10.0.%d.0/24", r))
		_, _ = tx.Exec(`INSERT INTO ipam_reseaux(prefixe, debut, fin, nom, site, premiere, derniere) VALUES (?, ?, ?, ?, '', ?, ?)`,
			p.String(), ipamOctets(fmt.Sprintf("10.0.%d.0", r)), ipamOctets(fmt.Sprintf("10.0.%d.255", r)), fmt.Sprintf("vlan%d", r), ts-86400, ts)
		for a := 1; a <= 100; a++ {
			machine := ""
			if a <= 10 {
				machine = noms[r*10+a-1]
			}
			ip := fmt.Sprintf("10.0.%d.%d", r, a)
			_, _ = tx.Exec(`INSERT INTO ipam_adresses(octets, mac, adresse, nom, machine, interface, site, sources, premiere, derniere) VALUES (?, ?, ?, '', ?, '', '', 1, ?, ?)`,
				ipamOctets(ip), fmt.Sprintf("aa:bb:cc:00:%02x:%02x", r, a), ip, machine, ts-86400, ts)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	// 5 hôtes Proxmox (m000 à m004) de 20 invités ; les invités 0 à 9 de
	// chaque hôte sont des machines du parc ; 300 conteneurs.
	var series []serieTest
	for h := 0; h < 5; h++ {
		hote := noms[h]
		for g := 0; g < 20; g++ {
			id := fmt.Sprint(100 + g)
			nom := fmt.Sprintf("invite-%d-%d", h, g)
			if g < 10 {
				nom = noms[10+h*10+g]
			}
			series = append(series,
				serieTest{[]string{"__name__", "mirador_pve_invite_info", "instance", hote, "id", id, "type", "qemu", "nom", nom, "noeud", hote}, constante(1)},
				serieTest{[]string{"__name__", "mirador_pve_invite_en_marche", "instance", hote, "id", id, "type", "qemu"}, constante(1)},
				serieTest{[]string{"__name__", "mirador_pve_invite_coeurs", "instance", hote, "id", id, "type", "qemu"}, constante(2)},
				serieTest{[]string{"__name__", "mirador_pve_invite_memoire_max_octets", "instance", hote, "id", id, "type", "qemu"}, constante(4 << 30)})
		}
	}
	for i := 0; i < 300; i++ {
		series = append(series, serieTest{[]string{"__name__", "node_docker_container_running", "instance", noms[10+i%60], "name", fmt.Sprintf("c%d", i), "restart_policy", "always"}, constante(1)})
	}
	// Vue physique : 10 switchs (m190 à m199) de 48 ports relevés en SNMP,
	// chaînés en LLDP ; les 190 autres machines (MAC de l'IPAM) et 400
	// appareils inconnus dans la table des MAC (1 à 3 par port : switchs
	// non gérés) ; une borne UniFi par switch, 30 clients Wi-Fi chacune.
	for sw := 0; sw < 10; sw++ {
		inst := noms[190+sw]
		etq := func(nom string, kv ...string) []string {
			return append([]string{"__name__", nom, "instance", inst}, kv...)
		}
		series = append(series, serieTest{etq("mirador_topo_equipement_info", "chassis", fmt.Sprintf("00:11:22:00:00:%02x", sw)), constante(1)})
		for idx := 1; idx <= 48; idx++ {
			i := fmt.Sprint(idx)
			series = append(series,
				serieTest{etq("mirador_topo_port_info", "ifIndex", i, "ifName", "ge-0/0/"+i), constante(1)},
				serieTest{etq("ifHighSpeed", "ifIndex", i), constante(1000)})
		}
		if sw > 0 {
			series = append(series, serieTest{etq("mirador_topo_voisin_info", "source", "lldp", "ifIndex", "48",
				"chassis", fmt.Sprintf("00:11:22:00:00:%02x", sw-1), "port", "ge-0/0/47"), constante(1)})
		}
		// 19 machines du parc, puis 40 inconnus sur 20 ports.
		for k := 0; k < 19; k++ {
			n := sw*19 + k
			mac := fmt.Sprintf("aa:bb:cc:00:%02x:%02x", n/10, n%10+1)
			series = append(series, serieTest{etq("mirador_topo_mac_info", "ifIndex", fmt.Sprint(k+1), "mac", mac), constante(1)})
		}
		for k := 0; k < 40; k++ {
			series = append(series, serieTest{etq("mirador_topo_mac_info", "ifIndex", fmt.Sprint(20+k/2), "mac", fmt.Sprintf("00:de:ad:%02x:00:%02x", sw, k)), constante(1)})
		}
		// Onglet Débits : compteurs d'octets des 48 ports.
		for idx := 1; idx <= 48; idx++ {
			i := fmt.Sprint(idx)
			series = append(series,
				serieTest{etq("ifHCInOctets", "ifIndex", i), compteurOctets(float64(idx * 10))},
				serieTest{etq("ifHCOutOctets", "ifIndex", i), compteurOctets(float64(idx))})
		}
		borne := fmt.Sprintf("78:45:58:00:00:%02x", sw)
		series = append(series,
			serieTest{[]string{"__name__", "unpoller_device_info", "instance", "unifi", "name", fmt.Sprintf("ap-%d", sw), "mac", borne, "type", "uap"}, constante(1)},
			serieTest{[]string{"__name__", "mirador_unifi_lien_info", "instance", "unifi", "name", fmt.Sprintf("ap-%d", sw), "mac", borne,
				"parent_mac", fmt.Sprintf("00:11:22:00:00:%02x", sw), "parent_port", "46", "type", "filaire", "genre", "equipement"}, constante(1000)})
		for k := 0; k < 30; k++ {
			series = append(series, serieTest{[]string{"__name__", "mirador_unifi_lien_info", "instance", "unifi", "name", fmt.Sprintf("tel-%d-%d", sw, k),
				"mac", fmt.Sprintf("02:00:00:%02x:00:%02x", sw, k), "parent_mac", borne, "type", "wifi", "genre", "client"}, constante(0)})
		}
	}
	// Onglet Débits : carte principale et compteurs de chaque machine,
	// plus une carte secondaire (docker0) à écarter.
	for _, n := range noms {
		for _, d := range []string{"eth0", "docker0"} {
			series = append(series,
				serieTest{[]string{"__name__", "node_network_receive_bytes_total", "instance", n, "device", d}, compteurOctets(40)},
				serieTest{[]string{"__name__", "node_network_transmit_bytes_total", "instance", n, "device", d}, compteurOctets(5)},
				serieTest{[]string{"__name__", "node_network_speed_bytes", "instance", n, "device", d}, constante(125e6)})
		}
		series = append(series, serieTest{[]string{"__name__", "mirador_adresse_info", "instance", n, "interface", "eth0", "principale", "1"}, constante(1)})
	}
	bc.metriquesSimulees(t, series)

	// Référence : page IPAM sur le même parc.
	ref := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			bc.get(cl, "/ipam")
		}
	})
	t.Logf("référence /ipam : %v/page, %d Kio alloués", time.Duration(ref.NsPerOp()), ref.AllocedBytesPerOp()/1024)
	for _, vue := range []string{"logique", "hebergement", "physique", "debits"} {
		for _, froid := range []bool{true, false} {
			taille := 0
			r := testing.Benchmark(func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					if froid {
						bc.c.cache.mu.Lock()
						bc.c.cache.tout = map[string]entreeRequete{}
						bc.c.cache.mu.Unlock()
					}
					code, corps, _ := bc.get(cl, "/network-map?vue="+vue)
					if code != 200 {
						b.Fatal(code)
					}
					taille = len(corps)
				}
			})
			t.Logf("vue %s, cache %s : %v/page, %d Kio de HTML, %d Kio alloués, %d allocations",
				vue, map[bool]string{true: "vidé", false: "gardé"}[froid], time.Duration(r.NsPerOp()), taille/1024, r.AllocedBytesPerOp()/1024, r.AllocsPerOp())
		}
	}
	// Onglet Débits avec une machine choisie : volet et courbe de la
	// dernière heure (2 requêtes de plage en plus).
	for _, froid := range []bool{true, false} {
		r := testing.Benchmark(func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if froid {
					bc.c.cache.mu.Lock()
					bc.c.cache.tout = map[string]entreeRequete{}
					bc.c.cache.mu.Unlock()
				}
				code, corps, _ := bc.get(cl, "/network-map?vue=debits&sel=p:m:m000")
				if code != 200 || !strings.Contains(corps, `class="sr-courbe"`) {
					b.Fatal(code, "pas de courbe")
				}
			}
		})
		t.Logf("vue debits + courbe, cache %s : %v/page, %d Kio alloués", map[bool]string{true: "vidé", false: "gardé"}[froid], time.Duration(r.NsPerOp()), r.AllocedBytesPerOp()/1024)
	}
	// Lot 4 (SPEC § 214.9) : exports, cache gardé (cas courant).
	for _, vue := range []string{"logique", "hebergement", "physique"} {
		for _, f := range []string{"svg", "drawio", "graphml", "csv", "json"} {
			taille := 0
			r := testing.Benchmark(func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					code, corps, _ := bc.get(cl, "/network-map/export?format="+f+"&vue="+vue)
					if code != 200 {
						b.Fatal(code, corps)
					}
					taille = len(corps)
				}
			})
			t.Logf("export %s %s : %v, %d Kio, %d Kio alloués", vue, f, time.Duration(r.NsPerOp()), taille/1024, r.AllocedBytesPerOp()/1024)
		}
	}
}
