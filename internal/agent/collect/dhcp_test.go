// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package collect

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/agent/metrics"
)

// Baux DHCP locaux (SPEC § 167) : dnsmasq, ISC dhcpd et Kea, chemins figés,
// baux expirés ou rendus écartés, doublons retirés.
func TestBauxDHCP(t *testing.T) {
	racine := t.TempDir()
	maintenant := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	ecrire := func(chemin, contenu string) {
		p := filepath.Join(racine, chemin)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(contenu), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	futur, passe := maintenant.Add(time.Hour).Unix(), maintenant.Add(-time.Hour).Unix()
	// dnsmasq (Pi-hole) : un bail en cours, un expiré, un sans fin, une ligne
	// IPv6 (IAID au lieu d'une MAC), un nom « * ».
	ecrire("etc/pihole/dhcp.leases", strings.Join([]string{
		itoa(futur) + " aa:bb:cc:00:00:01 192.168.1.20 portable-1 01:aa:bb:cc:00:00:01",
		itoa(passe) + " aa:bb:cc:00:00:02 192.168.1.21 ancien *",
		"0 aa:bb:cc:00:00:03 192.168.1.22 * *",
		"duid 00:01:00:01:2c:aa",
		itoa(futur) + " 1234567 fd00::22 tel *",
	}, "\n"))
	// ISC : deux blocs pour la même adresse (le dernier gagne), un libre.
	ecrire("var/lib/dhcp/dhcpd.leases", `# commentaire
lease 10.0.0.5 {
  starts 1 2026/12/07 10:00:00;
  ends 1 2026/12/07 11:00:00;
  binding state free;
  hardware ethernet 00:11:22:33:44:55;
}
lease 10.0.0.5 {
  starts 2 2026/12/08 11:00:00;
  ends 2 2026/12/08 13:00:00;
  binding state active;
  hardware ethernet 00:11:22:33:44:55;
  client-hostname "imprimante";
}
lease 10.0.0.6 {
  ends never;
  binding state free;
  hardware ethernet 00:11:22:33:44:66;
}
`)
	// Kea : en-tête, un bail actif, un rendu ensuite (état 2), nom avec un point final.
	ecrire("var/lib/kea/kea-leases4.csv", "address,hwaddr,client_id,valid_lifetime,expire,subnet_id,fqdn_fwd,fqdn_rev,hostname,state,user_context,pool_id\n"+
		"172.16.0.10,de:ad:be:ef:00:01,,3600,"+itoa(futur)+",1,0,0,camera.lan.,0,,0\n"+
		"172.16.0.11,de:ad:be:ef:00:02,,3600,"+itoa(futur)+",1,0,0,nas,0,,0\n"+
		"172.16.0.11,de:ad:be:ef:00:02,,0,"+itoa(futur)+",1,0,0,nas,2,,0\n")

	d := NewBauxDHCP(racine)
	d.maintenant = func() time.Time { return maintenant }
	var b metrics.Batch
	if err := d.Collecter(&b); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, x := range d.liste {
		got = append(got, x.adresse+"|"+x.mac+"|"+x.nom)
	}
	attendu := []string{
		"192.168.1.20|aa:bb:cc:00:00:01|portable-1",
		"192.168.1.22|aa:bb:cc:00:00:03|",
		"10.0.0.5|00:11:22:33:44:55|imprimante",
		"172.16.0.10|de:ad:be:ef:00:01|camera.lan",
	}
	if strings.Join(got, ";") != strings.Join(attendu, ";") {
		t.Errorf("baux :\n%v\nattendu :\n%v", got, attendu)
	}
	if len(b.Samples) != len(attendu) {
		t.Errorf("%d séries, %d attendues", len(b.Samples), len(attendu))
	}
	// Aucun fichier : rien, sans erreur.
	vide := NewBauxDHCP(t.TempDir())
	var b2 metrics.Batch
	if err := vide.Collecter(&b2); err != nil || len(b2.Samples) != 0 {
		t.Errorf("sans fichier : %v, %d séries", err, len(b2.Samples))
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestNomBail(t *testing.T) {
	for entree, attendu := range map[string]string{`"pc-1"`: "pc-1", "*": "", "a<script>b": "ascriptb", strings.Repeat("x", 100): strings.Repeat("x", 64)} {
		if got := nomBail(entree); got != attendu {
			t.Errorf("nomBail(%q) = %q", entree, got)
		}
	}
}

func FuzzBauxDHCP(f *testing.F) {
	f.Add([]byte("1765400000 aa:bb:cc:dd:ee:ff 192.168.1.20 pc *\nlease 10.0.0.5 {\nbinding state active;\n}\naddress,hwaddr\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		maintenant := time.Unix(1765000000, 0)
		for _, l := range [][]bail{bauxDnsmasq(b, maintenant), bauxISC(b, maintenant), bauxKea(b, maintenant)} {
			if len(l) > maxBaux {
				t.Fatal("trop de baux")
			}
		}
	})
}

// Coût d'une relecture (toutes les 5 min) : 4 096 baux ISC (fichier de
// ~1 Mo, chaque adresse vue deux fois) et dnsmasq.
func BenchmarkBauxDHCP(b *testing.B) {
	var isc, dns strings.Builder
	for k := 0; k < 2; k++ {
		for i := 0; i < maxBaux; i++ {
			fmt.Fprintf(&isc, "lease 10.%d.%d.%d {\n  ends 3 2030/01/01 00:00:00;\n  binding state active;\n  hardware ethernet 02:00:00:%02x:%02x:%02x;\n  client-hostname \"pc-%d\";\n}\n", k, i/256, i%256, k, i/256, i%256, i)
		}
	}
	for i := 0; i < maxBaux; i++ {
		fmt.Fprintf(&dns, "1900000000 02:00:00:00:%02x:%02x 10.1.%d.%d pc-%d *\n", i/256, i%256, i/256, i%256, i)
	}
	t := time.Unix(1765000000, 0)
	b.Run("isc", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = bauxISC([]byte(isc.String()), t)
		}
	})
	b.Run("dnsmasq", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = bauxDnsmasq([]byte(dns.String()), t)
		}
	})
}

// Bail Kea avec user_context (JSON, guillemets) : gardé ; noms avec virgule
// écrite « &#x2c » ; ligne coupée ignorée (revue du 22/12, SPEC § 285).
func TestBauxKeaUserContext(t *testing.T) {
	m := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	f := itoa(m.Add(time.Hour).Unix())
	brut := "192.168.9\naddress,hwaddr,client_id,valid_lifetime,expire,subnet_id,fqdn_fwd,fqdn_rev,hostname,state,user_context,pool_id\n" +
		"10.1.0.7,aa:bb:cc:dd:ee:01,,3600," + f + ",1,0,0,poste7,0,{ \"ISC\": { \"relay-agent-info\": { \"sub-options\": \"0x0104\" } } },0\n" +
		"10.1.0.8,aa:bb:cc:dd:ee:02,,3600," + f + ",1,0,0,poste8.,0,,0\r\n"
	b := bauxKea([]byte(brut), m)
	if len(b) != 2 {
		t.Fatalf("%d bail(s) : %+v", len(b), b)
	}
}
