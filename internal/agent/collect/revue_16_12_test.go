// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package collect

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/agent/metrics"
)

// Revue du 16/12, SPEC § 230 : une écoute « 0.0.0.0 » (IPv4 seulement)
// n'est plus confondue avec « :: » (IPv4 et IPv6) : étiquette ipv6="non"
// en plus, adresse toujours « * » (compatible avec un serveur ancien).
func TestEcouteIPv4SeuleMarquee(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "net"), 0o755); err != nil {
		t.Fatal(err)
	}
	// 22 : 0.0.0.0 seul ; 80 : 0.0.0.0 et :: ; 443 : :: seul ;
	// 8080 : 0.0.0.0 et une IPv6 précise (2001:db8::5).
	tcp := `  sl  local_address rem_address   st
   0: 00000000:0016 00000000:0000 0A 0 0 0 0 0 1
   1: 00000000:0050 00000000:0000 0A 0 0 0 0 0 1
   2: 00000000:1F90 00000000:0000 0A 0 0 0 0 0 1
`
	tcp6 := `  sl  local_address rem_address st
   0: 00000000000000000000000000000000:0050 00000000000000000000000000000000:0000 0A 0 0 0 0 0 1
   1: 00000000000000000000000000000000:01BB 00000000000000000000000000000000:0000 0A 0 0 0 0 0 1
   2: B80D0120000000000000000005000000:1F90 00000000000000000000000000000000:0000 0A 0 0 0 0 0 1
`
	if err := os.WriteFile(filepath.Join(dir, "net", "tcp"), []byte(tcp), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "net", "tcp6"), []byte(tcp6), 0o644); err != nil {
		t.Fatal(err)
	}
	e := NewEcoutes(dir)
	e.maintenant = func() time.Time { return time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC) }
	e.essayer = func(string) string { return "tcp" }
	b := &metrics.Batch{}
	_ = e.Collecter(b)
	for i := 0; i < 200 && func() bool { e.mu.Lock(); defer e.mu.Unlock(); return e.enCours }(); i++ {
		time.Sleep(5 * time.Millisecond)
	}
	b.Reset(0)
	_ = e.Collecter(b)
	vus := map[string]string{}
	for _, s := range b.Samples {
		if s.Name != "mirador_port_ecoute" {
			continue
		}
		lab := map[string]string{}
		for _, l := range s.Labels[:s.N] {
			lab[l.Name] = l.Value
		}
		vus[lab["port"]] = lab["adresse"] + "|ipv6=" + lab["ipv6"]
	}
	attendu := map[string]string{"22": "*|ipv6=non", "80": "*|ipv6=", "443": "*|ipv6=", "8080": "*|ipv6="}
	for port, a := range attendu {
		if vus[port] != a {
			t.Errorf("port %s : %q, attendu %q", port, vus[port], a)
		}
	}
	if len(vus) != len(attendu) {
		t.Errorf("ports : %v", vus)
	}
	// Essai local du port 22 en IPv4 (inchangé).
	for _, p := range e.ports {
		if p.port == 22 && !strings.HasPrefix(p.essai, "127.0.0.1:") {
			t.Errorf("essai du port 22 : %s", p.essai)
		}
	}
}
