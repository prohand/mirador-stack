// SPDX-License-Identifier: GPL-3.0-or-later

package decouverte

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const arp = `IP address       HW type     Flags       HW address            Mask     Device
192.168.1.20     0x1         0x2         aa:bb:cc:00:00:20     *        eth0
192.168.1.5      0x1         0x2         aa:bb:cc:00:00:05     *        eth0
192.168.1.9      0x1         0x0         00:00:00:00:00:00     *        eth0
192.168.1.5      0x1         0x2         aa:bb:cc:00:00:05     *        eth1
192.168.1.2      0x1         0x2         aa:bb:cc:00:00:02     *        eth0
203.0.113.7      0x1         0x2         aa:bb:cc:00:00:07     *        eth0
fe80::1          0x1         0x2         aa:bb:cc:00:00:08     *        eth0
mauvais
`

func procTest(t *testing.T, contenu string) string {
	t.Helper()
	d := t.TempDir()
	if err := os.MkdirAll(filepath.Join(d, "net"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "net", "arp"), []byte(contenu), 0o600); err != nil {
		t.Fatal(err)
	}
	return d
}

// Adresses : entrées complètes, IPv4 du LAN, sans les siennes ni doublon.
func TestAdresses(t *testing.T) {
	as, err := Adresses(procTest(t, arp), []netip.Addr{netip.MustParseAddr("192.168.1.2")})
	if err != nil {
		t.Fatal(err)
	}
	want := []netip.Addr{netip.MustParseAddr("192.168.1.5"), netip.MustParseAddr("192.168.1.20")}
	if !slices.Equal(as, want) {
		t.Fatalf("adresses : %v", as)
	}
	if _, err := Adresses(t.TempDir(), nil); err == nil {
		t.Error("table ARP absente : erreur attendue")
	}
}

// Plafond de MaxAdresses.
func TestAdressesPlafond(t *testing.T) {
	var b strings.Builder
	b.WriteString("en-tête\n")
	for i := range 1100 {
		b.WriteString(netip.AddrFrom4([4]byte{10, 0, byte(i / 256), byte(i % 256)}).String() + " 0x1 0x2 aa:bb:cc:dd:ee:ff * eth0\n")
	}
	as, err := Adresses(procTest(t, b.String()), nil)
	if err != nil || len(as) != MaxAdresses {
		t.Fatalf("%d adresses, %v", len(as), err)
	}
}

// Passer : ports ouverts dans l'ordre, liste fixe seulement, 4 à la fois
// au plus.
func TestPasser(t *testing.T) {
	ancien := essayer
	t.Cleanup(func() { essayer = ancien })
	var enCours, maxi atomic.Int32
	vus := map[uint16]bool{}
	ouverts := map[string]bool{"192.168.1.5:22": true, "192.168.1.5:8006": true, "192.168.1.20:631": true}
	var mu = make(chan struct{}, 1)
	essayer = func(_ context.Context, a netip.AddrPort) bool {
		n := enCours.Add(1)
		defer enCours.Add(-1)
		for {
			m := maxi.Load()
			if n <= m || maxi.CompareAndSwap(m, n) {
				break
			}
		}
		mu <- struct{}{}
		vus[a.Port()] = true
		<-mu
		time.Sleep(time.Millisecond)
		return ouverts[a.String()]
	}
	var as []netip.Addr
	for i := 1; i <= 10; i++ {
		as = append(as, netip.AddrFrom4([4]byte{192, 168, 1, byte(i * 5 % 256)}))
	}
	trouves := Passer(context.Background(), as)
	if len(trouves) != 3 || trouves[0].Port != 22 || trouves[1].Port != 8006 || trouves[2].Port != 631 {
		t.Fatalf("trouvés : %+v", trouves)
	}
	if maxi.Load() > Simultanes {
		t.Errorf("%d essais à la fois (au plus %d)", maxi.Load(), Simultanes)
	}
	for p := range vus {
		if !slices.Contains(Ports, int(p)) {
			t.Errorf("port %d hors de la liste fixe", p)
		}
	}
	// Arrêt : rien de plus après l'annulation.
	ctx, fin := context.WithCancel(context.Background())
	fin()
	if r := Passer(ctx, as); len(r) != 0 {
		t.Errorf("après arrêt : %+v", r)
	}
}

// Lot : une série par port ouvert, plus le nombre d'essais.
func TestLot(t *testing.T) {
	b := Lot([]Trouve{{netip.MustParseAddr("192.168.1.5"), 22}}, 7, time.Unix(1000, 0))
	if len(b.Common) != 1 || b.Common[0].Value != "decouverte" || b.TimestampMs != 1000000 || len(b.Samples) != 2 {
		t.Fatalf("lot : %+v", b)
	}
	e, p := b.Samples[0], b.Samples[1]
	if e.Name != "mirador_decouverte_essais" || e.Value != 7 {
		t.Errorf("essais : %+v", e)
	}
	if p.Name != "mirador_decouverte_port" || p.Value != 1 || p.N != 2 || p.Labels[0].Value != "192.168.1.5" || p.Labels[1].Value != "22" {
		t.Errorf("port : %+v", p)
	}
}
