// SPDX-License-Identifier: GPL-3.0-or-later

package dhcpvu

import (
	"bytes"
	"encoding/binary"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mirador-stack/internal/agent/metrics"
)

var macTest = net.HardwareAddr{2, 0, 0, 0, 0, 1}

// reponse : paquet d'un serveur DHCP à la demande d, avec ces options.
func reponse(d []byte, options ...byte) []byte {
	b := bytes.Clone(d[:enTete])
	b[0] = 2
	return append(append(b, options...), 255)
}

func TestDemandeEtOffre(t *testing.T) {
	d := demande(0xCAFE0001, macTest)
	if len(d) != 300 || d[0] != 1 || binary.BigEndian.Uint16(d[10:]) != drapeauDiffus || !bytes.Equal(d[240:243], []byte{53, 1, 1}) {
		t.Fatalf("demande : %v", d[:250])
	}
	if bytes.Contains(d[enTete:], []byte{53, 1, 3}) {
		t.Fatal("jamais de REQUEST")
	}
	source := netip.MustParseAddr("192.0.2.9")
	complete := []byte{0, 53, 1, 2, 54, 4, 192, 0, 2, 1, 3, 8, 192, 0, 2, 254, 192, 0, 2, 253, 6, 4, 9, 9, 9, 9}
	voulu := Serveur{Serveur: "192.0.2.1", Passerelle: "192.0.2.254", DNS: "9.9.9.9"}
	if s, ok := offre(reponse(d, complete...), 0xCAFE0001, macTest, source); !ok || s != voulu {
		t.Errorf("%+v %v", s, ok)
	}
	// Sans option 54 : l'adresse d'où vient le paquet.
	if s, ok := offre(reponse(d, 53, 1, 2), 0xCAFE0001, macTest, source); !ok || s.Serveur != "192.0.2.9" {
		t.Errorf("%+v %v", s, ok)
	}
	autre := net.HardwareAddr{2, 0, 0, 0, 0, 2}
	for nom, faux := range map[string]bool{
		"autre demande":     ok(offre(reponse(d, complete...), 1, macTest, source)),
		"autre machine":     ok(offre(reponse(d, complete...), 0xCAFE0001, autre, source)),
		"accusé (ACK)":      ok(offre(reponse(d, 53, 1, 5), 0xCAFE0001, macTest, source)),
		"notre demande":     ok(offre(d, 0xCAFE0001, macTest, source)),
		"trop court":        ok(offre(d[:200], 0xCAFE0001, macTest, source)),
		"option coupée":     ok(offre(append(reponse(d)[:enTete], 53, 9, 2), 0xCAFE0001, macTest, source)),
		"serveur diffusion": ok(offre(reponse(d, 53, 1, 2, 54, 4, 255, 255, 255, 255), 0xCAFE0001, macTest, netip.Addr{})),
	} {
		if faux {
			t.Errorf("%s : accepté", nom)
		}
	}
}

func ok(_ Serveur, v bool) bool { return v }

func FuzzOffre(f *testing.F) {
	d := demande(7, macTest)
	f.Add(reponse(d, 53, 1, 2, 54, 4, 192, 0, 2, 1))
	f.Add(reponse(d, 53, 1, 2, 3, 255, 1))
	f.Fuzz(func(t *testing.T, b []byte) {
		s, ok := offre(b, 7, macTest, netip.MustParseAddr("192.0.2.9"))
		if ok && (!ipv4(s.Serveur) || !ipOuVide(s.Passerelle) || !ipOuVide(s.DNS)) {
			t.Errorf("%+v", s)
		}
	})
}

func TestUtilisable(t *testing.T) {
	const flags = net.FlagUp | net.FlagBroadcast
	ip := []net.Addr{&net.IPNet{IP: net.IPv4(192, 0, 2, 5), Mask: net.CIDRMask(24, 32)}}
	for nom, x := range map[string]struct {
		i      net.Interface
		a      []net.Addr
		attend bool
	}{
		"carte":       {net.Interface{Name: "eth0", Flags: flags, HardwareAddr: macTest}, ip, true},
		"vlan":        {net.Interface{Name: "eth0.20", Flags: flags, HardwareAddr: macTest}, ip, true},
		"pont":        {net.Interface{Name: "vmbr0", Flags: flags, HardwareAddr: macTest}, ip, true},
		"docker":      {net.Interface{Name: "docker0", Flags: flags, HardwareAddr: macTest}, ip, false},
		"arrêtée":     {net.Interface{Name: "eth1", Flags: net.FlagBroadcast, HardwareAddr: macTest}, ip, false},
		"sans IPv4":   {net.Interface{Name: "eth2", Flags: flags, HardwareAddr: macTest}, nil, false},
		"tunnel":      {net.Interface{Name: "wg0", Flags: net.FlagUp | net.FlagPointToPoint}, ip, false},
		"nom bizarre": {net.Interface{Name: "a b", Flags: flags, HardwareAddr: macTest}, ip, false},
	} {
		if utilisable(x.i, x.a) != x.attend {
			t.Errorf("%s", nom)
		}
	}
}

func lire(t *testing.T, l *Lecteur) map[string]bool {
	t.Helper()
	b := metrics.NewBatch(16, nil)
	b.Reset(0)
	if err := l.Collecter(b); err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, s := range b.Samples[:b.Len()] {
		k := s.Name
		for _, e := range s.Labels[:s.N] {
			k += " " + e.Value
		}
		out[k] = true
	}
	return out
}

func TestLecteur(t *testing.T) {
	d := t.TempDir()
	m := time.Unix(1_790_000_000, 0)
	l := &Lecteur{Dossier: d, Maintenant: func() time.Time { return m }}
	if p := lire(t, l); len(p) != 0 {
		t.Errorf("option pas installée : %v", p)
	}
	ecrire := func(s ...Serveur) {
		t.Helper()
		f := Fichier{V: version, T: m.Unix(), Interfaces: []string{"eth0"}, Serveurs: s, Echecs: []Echec{{"eth1", MotifPort}}}
		if err := f.Ecrire(d); err != nil {
			t.Fatal(err)
		}
	}
	a := Serveur{Serveur: "192.0.2.1", Interface: "eth0", Passerelle: "192.0.2.254"}
	const vuA = "mirador_dhcp_serveur_vu 192.0.2.1 eth0 192.0.2.254 "
	ecrire(a)
	if p := lire(t, l); !p[vuA] || !p["mirador_dhcp_recherche_echec eth1 port"] || !p["mirador_dhcp_recherche_timestamp_seconds"] {
		t.Errorf("%v", p)
	}
	// Une recherche sans réponse ne l'oublie pas tout de suite.
	m = m.Add(15 * time.Minute)
	ecrire()
	if p := lire(t, l); !p[vuA] {
		t.Errorf("oublié trop tôt : %v", p)
	}
	m = m.Add(30 * time.Minute)
	ecrire()
	if p := lire(t, l); p[vuA] {
		t.Errorf("gardé trop longtemps : %v", p)
	}
	// Service arrêté : plus rien.
	m = m.Add(2 * time.Hour)
	if p := lire(t, l); len(p) != 0 {
		t.Errorf("vieux fichier : %v", p)
	}
	// Fichier abîmé ou piégé : refusé en entier.
	for _, mauvais := range []string{"{", `{"v":9}`, `{"v":1,"t":%d,"serveurs":[{"serveur":"<b>","interface":"eth0"}]}`,
		`{"v":1,"t":%d,"serveurs":[{"serveur":"192.0.2.1","interface":"e\nth"}]}`, `{"v":1,"t":%d,"echecs":[{"interface":"eth0","motif":"x"}]}`} {
		if err := os.WriteFile(filepath.Join(d, fichier), bytes.ReplaceAll([]byte(mauvais), []byte("%d"), []byte("1790009900")), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := l.lire(m); err == nil || err == errVieux {
			t.Errorf("accepté : %s (%v)", mauvais, err)
		}
	}
}
