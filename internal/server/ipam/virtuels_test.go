// SPDX-License-Identifier: GPL-3.0-or-later

package ipam

import (
	"context"
	"net/netip"
	"regexp"
	"testing"
	"time"
)

// Retour du 13/12 : « lxdbr0 de z2m » (pont LXD interne) apparaissait
// comme un sous-réseau, et « ens18 de ansible » nommait le réseau d'après
// une machine. Ce qu'avait enregistré l'ancienne version disparaît au tour
// suivant ; le nom trouvé automatiquement devient vide (le préfixe est
// montré) ; un réseau créé à la main et une note restent.
func TestPontsInternesEtNoms(t *testing.T) {
	db := ouvrir(t)
	ctx := context.Background()
	reg := Defaut()
	reg.Actif = true
	activer(t, db, reg)
	t0 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	avant := t0.Add(-time.Hour).Unix()
	// État laissé par l'ancienne version.
	for _, x := range []struct {
		p, nom string
		manuel int
	}{
		{"192.168.10.0/24", "eth0 de nas", 0},     // revu à ce tour : renommé
		{"10.245.44.0/24", "lxdbr0 de z2m", 0},    // pont LXD : retiré
		{"172.17.0.0/16", "docker0 de pve1", 1},   // créé à la main : gardé
		{"192.168.99.0/24", "ens19 de backup", 0}, // pas revu mais vrai réseau : gardé
	} {
		if _, err := db.Exec(`INSERT INTO ipam_reseaux(prefixe, debut, fin, nom, site, vlan, dhcp_debut, dhcp_fin, premiere, derniere, manuel)
			VALUES (?, x'', x'', ?, 'maison', 0, '', '', ?, ?, ?)`, x.p, x.nom, avant, avant, x.manuel); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO ipam_adresses(octets, mac, adresse, nom, machine, interface, site, sources, premiere, derniere)
		VALUES (?, '00:16:3e:00:00:01', '10.245.44.1', '', 'z2m', 'lxdbr0', 'maison', 1, ?, ?),
		       (?, '00:11:22:00:00:09', '192.168.99.9', '', 'backup', 'ens19', 'maison', 1, ?, ?)`,
		octets(netip.MustParseAddr("10.245.44.1")), avant, avant, octets(netip.MustParseAddr("192.168.99.9")), avant, avant); err != nil {
		t.Fatal(err)
	}
	s := &Suivi{DB: db, Lecteur: parc()}
	if err := s.Tour(ctx, t0); err != nil {
		t.Fatal(err)
	}
	noms := map[string]string{}
	rows, err := db.Query(`SELECT prefixe, nom FROM ipam_reseaux`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var p, n string
		_ = rows.Scan(&p, &n)
		noms[p] = n
	}
	_ = rows.Close()
	if n, ok := noms["192.168.10.0/24"]; !ok || n != "" {
		t.Errorf("réseau revu : nom %q (attendu vide)", n)
	}
	if _, ok := noms["10.245.44.0/24"]; ok {
		t.Error("pont LXD gardé")
	}
	if _, ok := noms["172.17.0.0/16"]; !ok {
		t.Error("réseau créé à la main retiré")
	}
	if _, ok := noms["192.168.99.0/24"]; !ok {
		t.Error("vrai réseau retiré avant la fin de l'historique")
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM ipam_adresses WHERE adresse = '10.245.44.1'`).Scan(&n)
	if n != 0 {
		t.Error("adresse du pont LXD gardée")
	}
	_ = db.QueryRow(`SELECT COUNT(*) FROM ipam_adresses WHERE adresse = '192.168.99.9'`).Scan(&n)
	if n != 1 {
		t.Error("adresse d'un vrai réseau retirée")
	}
}

// Les ponts internes connus sont reconnus, pas ceux qui portent l'adresse
// de la machine sur le vrai réseau (Proxmox vmbr0, eth0, ens18…).
func TestInterfacesVirtuelles(t *testing.T) {
	re := regexp.MustCompile(`^(?:` + interfacesVirtuelles + `)$`)
	for _, i := range []string{"docker0", "br-1a2b3c", "veth12ab", "virbr0", "lxcbr0", "lxdbr0", "incusbr0", "podman0", "cni0", "cali123", "flannel.1"} {
		if !re.MatchString(i) {
			t.Errorf("%s : pas reconnu", i)
		}
	}
	for _, i := range []string{"vmbr0", "eth0", "ens18", "enp3s0", "wlan0", "bond0", "eth0.20", "wg0"} {
		if re.MatchString(i) {
			t.Errorf("%s : pris pour un pont interne", i)
		}
	}
}
