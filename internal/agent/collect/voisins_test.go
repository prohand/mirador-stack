// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package collect

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"mirador-stack/internal/agent/metrics"
)

// --- Fabrication de messages netlink (comme les envoie le noyau) -------------

// attrNL : un attribut (longueur, type, valeur), aligné sur 4 octets.
func attrNL(typ uint16, valeur []byte) []byte {
	b := make([]byte, alignerNL(4+len(valeur)))
	binary.NativeEndian.PutUint16(b[0:2], uint16(4+len(valeur)))
	binary.NativeEndian.PutUint16(b[2:4], typ)
	copy(b[4:], valeur)
	return b
}

// ndmsgNL : en-tête d'un voisin (famille, index de l'interface, état).
func ndmsgNL(famille byte, index int32, etat uint16) []byte {
	b := make([]byte, unix.SizeofNdMsg)
	b[0] = famille
	binary.NativeEndian.PutUint32(b[4:8], uint32(index))
	binary.NativeEndian.PutUint16(b[8:10], etat)
	return b
}

// msgNL : un message netlink complet (en-tête + corps), aligné.
func msgNL(typ uint16, seq uint32, morceaux ...[]byte) []byte {
	var corps []byte
	for _, m := range morceaux {
		corps = append(corps, m...)
	}
	b := make([]byte, alignerNL(unix.SizeofNlMsghdr+len(corps)))
	binary.NativeEndian.PutUint32(b[0:4], uint32(unix.SizeofNlMsghdr+len(corps)))
	binary.NativeEndian.PutUint16(b[4:6], typ)
	binary.NativeEndian.PutUint16(b[6:8], unix.NLM_F_MULTI)
	binary.NativeEndian.PutUint32(b[8:12], seq)
	copy(b[unix.SizeofNlMsghdr:], corps)
	return b
}

// voisinNL : message RTM_NEWNEIGH pour une adresse et une MAC (nil = sans).
func voisinNL(seq uint32, famille byte, index int32, etat uint16, ip string, mac []byte) []byte {
	a := netip.MustParseAddr(ip)
	dst := a.AsSlice()
	m := [][]byte{ndmsgNL(famille, index, etat), attrNL(unix.NDA_DST, dst)}
	if mac != nil {
		m = append(m, attrNL(unix.NDA_LLADDR, mac))
	}
	return msgNL(unix.RTM_NEWNEIGH, seq, m...)
}

var (
	macA = []byte{0xaa, 0xbb, 0xcc, 0x00, 0x00, 0x01}
	macB = []byte{0xBC, 0x24, 0x11, 0x00, 0x00, 0x02}
)

func cles(l []voisin) []string {
	var out []string
	for _, v := range l {
		out = append(out, v.adresse+" "+v.mac+" "+v.iface)
	}
	return out
}

// --- /proc/net/arp ------------------------------------------------------------

const arpExemple = `IP address       HW type     Flags       HW address            Mask     Device
192.168.1.1      0x1         0x2         AA:BB:CC:00:00:01     *        eth0
192.168.1.20     0x1         0x0         00:00:00:00:00:00     *        eth0
192.168.1.21     0x1         0x2         00:00:00:00:00:00     *        eth0
192.168.1.255    0x1         0x6         ff:ff:ff:ff:ff:ff     *        eth0
224.0.0.251      0x1         0x6         01:00:5e:00:00:fb     *        eth0
127.0.0.1        0x1         0x2         aa:bb:cc:00:00:09     *        lo
0.0.0.0          0x1         0x2         aa:bb:cc:00:00:0a     *        eth0
169.254.10.10    0x1         0x2         aa:bb:cc:00:00:0b     *        eth0
192.168.1.1      0x1         0x2         aa:bb:cc:00:00:01     *        eth0
192.168.1.1      0x1         0x2         aa:bb:cc:00:00:01     *        vlan10
10.0.0.5         0x20        0x6         80:00:00:48:fe:80:00:00:00:00:00:00:00:02:c9:03:00:0e:65:51     *        ib0
10.0.0.6         0x1         0x2         bc:24:11:00:00:02     *        vmbr0
ligne abîmée
10.0.0.7 0x1 0xZZ bc:24:11:00:00:03 * eth0
`

func TestLireArp(t *testing.T) {
	dir := t.TempDir()
	chemin := filepath.Join(dir, "arp")
	os.WriteFile(chemin, []byte(arpExemple), 0o644)
	tab := nouvelleTable()
	if err := lireArp(chemin, tab); err != nil {
		t.Fatal(err)
	}
	attendu := []string{
		"192.168.1.1 aa:bb:cc:00:00:01 eth0", // MAC en minuscules, doublon retiré
		"169.254.10.10 aa:bb:cc:00:00:0b eth0",
		"192.168.1.1 aa:bb:cc:00:00:01 vlan10", // même couple, autre interface : gardé
		"10.0.0.6 bc:24:11:00:00:02 vmbr0",
	}
	if got := cles(tab.liste); !slices.Equal(got, attendu) {
		t.Errorf("voisins lus :\n%v\nattendus :\n%v", got, attendu)
	}
	if err := lireArp(filepath.Join(dir, "absent"), nouvelleTable()); err == nil {
		t.Error("fichier absent : erreur attendue")
	}
}

// --- netlink ------------------------------------------------------------------

func TestAnalyserNetlink(t *testing.T) {
	noms := map[int32]string{2: "eth0", 3: "vmbr0"}
	const seq = 7
	var buf []byte
	ajout := func(m []byte) { buf = append(buf, m...) }
	ajout(voisinNL(seq, unix.AF_INET, 2, unix.NUD_REACHABLE, "192.168.1.1", macA))
	ajout(voisinNL(seq, unix.AF_INET6, 2, unix.NUD_STALE, "2001:db8::1", macB))
	ajout(voisinNL(seq, unix.AF_INET6, 3, unix.NUD_DELAY, "2001:db8::2", macA))
	ajout(voisinNL(seq, unix.AF_INET, 3, unix.NUD_PROBE, "10.0.0.6", macB))
	ajout(voisinNL(seq, unix.AF_INET, 3, unix.NUD_PERMANENT, "10.0.0.7", macA))
	// Refusés : états, adresses, MAC, interface, famille, autre demande.
	ajout(voisinNL(seq, unix.AF_INET, 2, unix.NUD_FAILED, "192.168.1.30", macA))
	ajout(voisinNL(seq, unix.AF_INET, 2, unix.NUD_INCOMPLETE, "192.168.1.31", nil))
	ajout(voisinNL(seq, unix.AF_INET, 2, unix.NUD_NOARP, "192.168.1.32", macA))
	ajout(voisinNL(seq, unix.AF_INET6, 2, unix.NUD_REACHABLE, "fe80::1", macA))
	ajout(voisinNL(seq, unix.AF_INET6, 2, unix.NUD_NOARP, "ff02::1", []byte{0x33, 0x33, 0, 0, 0, 1}))
	ajout(voisinNL(seq, unix.AF_INET6, 2, unix.NUD_REACHABLE, "ff02::fb", macA))
	ajout(voisinNL(seq, unix.AF_INET6, 2, unix.NUD_REACHABLE, "::1", macA))
	ajout(voisinNL(seq, unix.AF_INET6, 2, unix.NUD_REACHABLE, "::", macA))
	ajout(voisinNL(seq, unix.AF_INET, 2, unix.NUD_STALE, "192.168.1.40", []byte{0, 0, 0, 0, 0, 0}))
	ajout(voisinNL(seq, unix.AF_INET, 2, unix.NUD_STALE, "192.168.1.41", []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}))
	ajout(voisinNL(seq, unix.AF_INET, 2, unix.NUD_STALE, "192.168.1.42", []byte{1, 2, 3, 4}))
	ajout(voisinNL(seq, unix.AF_INET, 9, unix.NUD_STALE, "192.168.1.43", macA))                // interface inconnue
	ajout(voisinNL(seq, unix.AF_BRIDGE, 2, unix.NUD_PERMANENT, "192.168.1.44", macA))          // table du pont
	ajout(voisinNL(seq, unix.AF_INET, 2, unix.NUD_STALE, "2001:db8::9", macA))                 // famille ≠ adresse
	ajout(voisinNL(seq+1, unix.AF_INET, 2, unix.NUD_REACHABLE, "192.168.1.45", macA))          // autre demande
	ajout(msgNL(unix.RTM_NEWNEIGH, seq, []byte{2, 0, 0}))                                      // trop court : ignoré
	ajout(msgNL(unix.RTM_NEWNEIGH, seq, ndmsgNL(unix.AF_INET, 2, unix.NUD_STALE), []byte{99})) // attribut abîmé
	ajout(voisinNL(seq, unix.AF_INET, 2, unix.NUD_REACHABLE, "192.168.1.1", macA))             // doublon

	tab := nouvelleTable()
	fini, err := analyserNetlink(buf, seq, noms, tab)
	if err != nil || fini {
		t.Fatalf("sans NLMSG_DONE : fini %v, erreur %v", fini, err)
	}
	attendu := []string{
		"192.168.1.1 aa:bb:cc:00:00:01 eth0",
		"2001:db8::1 bc:24:11:00:00:02 eth0",
		"2001:db8::2 aa:bb:cc:00:00:01 vmbr0",
		"10.0.0.6 bc:24:11:00:00:02 vmbr0",
		"10.0.0.7 aa:bb:cc:00:00:01 vmbr0",
	}
	if got := cles(tab.liste); !slices.Equal(got, attendu) {
		t.Errorf("voisins gardés :\n%v\nattendus :\n%v", got, attendu)
	}

	// Fin de la réponse.
	fini, err = analyserNetlink(msgNL(unix.NLMSG_DONE, seq, []byte{0, 0, 0, 0}), seq, noms, tab)
	if !fini || err != nil {
		t.Errorf("NLMSG_DONE : fini %v, erreur %v", fini, err)
	}
	// Erreur du noyau (-EPERM).
	code := make([]byte, 4)
	binary.NativeEndian.PutUint32(code, uint32(0xffffffff)) // -1 = EPERM
	if _, err := analyserNetlink(msgNL(unix.NLMSG_ERROR, seq, code), seq, noms, tab); !errors.Is(err, unix.EPERM) {
		t.Errorf("NLMSG_ERROR : %v, EPERM attendu", err)
	}
	// Message tronqué (longueur annoncée plus grande que les données).
	tronque := voisinNL(seq, unix.AF_INET, 2, unix.NUD_REACHABLE, "192.168.1.50", macA)
	if _, err := analyserNetlink(tronque[:20], seq, noms, nouvelleTable()); err == nil {
		t.Error("message tronqué : erreur attendue")
	}
	// Données vides : rien, pas d'erreur.
	if fini, err := analyserNetlink(nil, seq, noms, nouvelleTable()); fini || err != nil {
		t.Errorf("vide : %v %v", fini, err)
	}
}

func TestDemandeVoisins(t *testing.T) {
	d := demandeVoisins(5)
	ne := binary.NativeEndian
	if len(d) != 28 || ne.Uint32(d[0:4]) != 28 || ne.Uint16(d[4:6]) != unix.RTM_GETNEIGH ||
		ne.Uint16(d[6:8]) != unix.NLM_F_REQUEST|unix.NLM_F_DUMP || ne.Uint32(d[8:12]) != 5 || d[16] != unix.AF_UNSPEC {
		t.Errorf("demande : % x", d)
	}
}

// Sur la machine du test : la vraie table (rien n'est envoyé sur le réseau).
// Si netlink est refusé ici, le test est sauté (c'est le cas du service durci).
func TestLireVoisinsNetlinkReel(t *testing.T) {
	tab := nouvelleTable()
	if err := lireVoisinsNetlink(tab); err != nil {
		t.Skipf("netlink indisponible ici : %v", err)
	}
	for _, v := range tab.liste {
		ip := netip.MustParseAddr(v.adresse)
		if !adresseVoisinGardee(ip) || v.iface == "" || len(v.mac) != 17 || strings.ToLower(v.mac) != v.mac {
			t.Errorf("voisin non filtré : %+v", v)
		}
	}
	t.Logf("%d voisins lus par netlink", len(tab.liste))
}

// --- Limite et collecteur -----------------------------------------------------

func TestVoisinsLimite(t *testing.T) {
	tab := nouvelleTable()
	for i := range 5000 {
		ip := netip.AddrFrom4([4]byte{10, 1, byte(i >> 8), byte(i)})
		tab.ajouter(ip, []byte{2, 0, 0, 0, byte(i >> 8), byte(i)}, "eth0")
	}
	if len(tab.liste) != maxVoisins || !tab.pleine() {
		t.Errorf("%d voisins gardés, %d attendus", len(tab.liste), maxVoisins)
	}
	// La lecture netlink s'arrête dès que la table est pleine.
	fini, err := analyserNetlink(voisinNL(1, unix.AF_INET, 2, unix.NUD_REACHABLE, "192.168.9.9", macA), 1, map[int32]string{2: "eth0"}, tab)
	if !fini || err != nil || len(tab.liste) != maxVoisins {
		t.Errorf("table pleine : fini %v, erreur %v, %d voisins", fini, err, len(tab.liste))
	}
}

func seriesVoisins(t *testing.T, v *Voisins) ([]string, error) {
	t.Helper()
	b := &metrics.Batch{}
	err := v.Collecter(b)
	var out []string
	for _, s := range b.Samples {
		if s.Name != "mirador_voisin_info" || s.Value != 1 {
			t.Fatalf("série inattendue : %+v", s)
		}
		lab := map[string]string{}
		for _, l := range s.Labels[:s.N] {
			lab[l.Name] = l.Value
		}
		if len(lab) != 3 {
			t.Fatalf("étiquettes : %v", lab)
		}
		out = append(out, lab["adresse"]+" "+lab["mac"]+" "+lab["interface"])
	}
	return out, err
}

func TestVoisinsCollecter(t *testing.T) {
	proc := t.TempDir()
	os.MkdirAll(filepath.Join(proc, "net"), 0o755)
	os.WriteFile(filepath.Join(proc, "net", "arp"), []byte(arpExemple), 0o644)
	horloge := time.Unix(1_000_000, 0)

	// netlink refusé (service durci, conteneur) : /proc/net/arp seul, sans erreur.
	v := NewVoisins(proc)
	v.maintenant = func() time.Time { return horloge }
	v.netlink = func(*tableVoisins) error { return unix.EAFNOSUPPORT }
	got, err := seriesVoisins(t, v)
	if err != nil || len(got) != 4 || got[0] != "192.168.1.1 aa:bb:cc:00:00:01 eth0" {
		t.Fatalf("netlink refusé : %v %v", got, err)
	}

	// netlink accepté : IPv6 en plus, doublons avec /proc/net/arp retirés.
	v = NewVoisins(proc)
	v.maintenant = func() time.Time { return horloge }
	v.netlink = func(tab *tableVoisins) error {
		buf := append(voisinNL(1, unix.AF_INET, 2, unix.NUD_REACHABLE, "192.168.1.1", macA),
			voisinNL(1, unix.AF_INET6, 2, unix.NUD_STALE, "2001:db8::1", macB)...)
		_, err := analyserNetlink(buf, 1, map[int32]string{2: "eth0"}, tab)
		return err
	}
	got, err = seriesVoisins(t, v)
	attendu := []string{
		"192.168.1.1 aa:bb:cc:00:00:01 eth0",
		"2001:db8::1 bc:24:11:00:00:02 eth0",
		"169.254.10.10 aa:bb:cc:00:00:0b eth0",
		"192.168.1.1 aa:bb:cc:00:00:01 vlan10",
		"10.0.0.6 bc:24:11:00:00:02 vmbr0",
	}
	if err != nil || !slices.Equal(got, attendu) {
		t.Fatalf("netlink + arp :\n%v (%v)\nattendus :\n%v", got, err, attendu)
	}

	// Relu toutes les 5 min seulement ; envoyé à chaque passage.
	os.WriteFile(filepath.Join(proc, "net", "arp"), []byte("IP address HW type Flags HW address Mask Device\n"), 0o644)
	v.netlink = func(*tableVoisins) error { return unix.EPERM }
	horloge = horloge.Add(time.Minute)
	if got, _ := seriesVoisins(t, v); len(got) != len(attendu) {
		t.Errorf("avant 5 min : %v", got)
	}
	horloge = horloge.Add(5 * time.Minute)
	if got, err := seriesVoisins(t, v); len(got) != 0 || err != nil {
		t.Errorf("après 5 min, table vide : %v %v", got, err)
	}

	// Rien de lisible du tout : erreur (comptée par l'agent, au journal en debug).
	v = NewVoisins(t.TempDir())
	v.netlink = func(*tableVoisins) error { return unix.EAFNOSUPPORT }
	if got, err := seriesVoisins(t, v); err == nil || len(got) != 0 {
		t.Errorf("ni arp ni netlink : %v %v", got, err)
	}
}

// Coût d'une relecture (toutes les 5 min) avec 1 000 voisins : 600 IPv4
// (vus par netlink ET dans /proc/net/arp, doublons retirés) et 400 IPv6.
// Lecture du fichier, analyse des messages netlink (déjà reçus), filtres.
func BenchmarkVoisins1000(b *testing.B) {
	proc := b.TempDir()
	os.MkdirAll(filepath.Join(proc, "net"), 0o755)
	var sb strings.Builder
	sb.WriteString("IP address       HW type     Flags       HW address            Mask     Device\n")
	var nl []byte
	for i := range 600 {
		ip := fmt.Sprintf("10.%d.%d.%d", i/250, i%250+1, 7)
		mac := []byte{0xbc, 0x24, 0x11, 0, byte(i >> 8), byte(i)}
		fmt.Fprintf(&sb, "%-16s 0x1         0x2         %s     *        eth0\n", ip, fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", mac[0], mac[1], mac[2], mac[3], mac[4], mac[5]))
		nl = append(nl, voisinNL(seqVoisins, unix.AF_INET, 2, unix.NUD_REACHABLE, ip, mac)...)
	}
	for i := range 400 {
		ip := fmt.Sprintf("2001:db8::%x", i+1)
		nl = append(nl, voisinNL(seqVoisins, unix.AF_INET6, 2, unix.NUD_STALE, ip, []byte{0xbc, 0x24, 0x12, 0, byte(i >> 8), byte(i)})...)
	}
	nl = append(nl, msgNL(unix.NLMSG_DONE, seqVoisins, []byte{0, 0, 0, 0})...)
	os.WriteFile(filepath.Join(proc, "net", "arp"), []byte(sb.String()), 0o644)
	noms := map[int32]string{1: "lo", 2: "eth0"}
	v := NewVoisins(proc)
	v.netlink = func(t *tableVoisins) error {
		_, err := analyserNetlink(nl, seqVoisins, noms, t)
		return err
	}
	if l, err := v.lire(); err != nil || len(l) != 1000 {
		b.Fatalf("%d voisins, erreur %v", len(l), err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := v.lire(); err != nil {
			b.Fatal(err)
		}
	}
}
