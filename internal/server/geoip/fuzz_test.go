// SPDX-License-Identifier: GPL-3.0-or-later

package geoip

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

// FuzzBases : bases des pays et des hébergeurs abîmées (SPEC § 554).
func FuzzBases(f *testing.F) {
	var bonnes bytes.Buffer
	for i := range 1100 {
		fmt.Fprintf(&bonnes, "2.%d.%d.0,2.%d.%d.255,FR\n", i/256, i%256, i/256, i%256)
	}
	debut := bonnes.Bytes()
	f.Add([]byte("2.0.0.0,2.0.0.255,DE\n255.255.255.0,255.255.255.255,US\n2001:db8::,2001:db8::ffff,NL\n"))
	f.Add([]byte("9.0.0.0,1.0.0.0,FR\n::,ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff,ZZ\n203.0.113.0,203.0.113.255,64500,\"Un \"\"nom\"\"\"\n"))
	ips := []netip.Addr{netip.MustParseAddr("2.0.0.1"), netip.MustParseAddr("203.0.113.7"), netip.MustParseAddr("2001:db8::1"), netip.MustParseAddr("255.255.255.255"), netip.MustParseAddr("::")}
	f.Fuzz(func(t *testing.T, b []byte) {
		c := filepath.Join(t.TempDir(), "base.gz")
		var z bytes.Buffer
		w := gzip.NewWriter(&z)
		_, _ = w.Write(debut)
		_, _ = w.Write(b)
		_ = w.Close()
		if err := os.WriteFile(c, z.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		if tab, err := lire(c); err == nil {
			base := &Base{table: tab}
			for _, ip := range ips {
				if p := base.Pays(ip); p != "" && len(p) != 2 {
					t.Fatalf("pays %q", p)
				}
			}
		}
		if err := os.WriteFile(c, b, 0o600); err != nil { // pas même compressé
			t.Fatal(err)
		}
		_, _ = lire(c)
		_, _ = chercherReseaux(c, ips)
	})
}
