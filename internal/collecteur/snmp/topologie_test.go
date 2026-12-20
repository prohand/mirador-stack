// SPDX-License-Identifier: GPL-3.0-or-later

package snmp

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
)

// switchSimule : 4 ports ; LLDP sur les ports 1 (pve1) et 2 (autre switch),
// CDP sur le port 3 (Cisco), 1 MAC sur le port 1, 40 sur le port 4 (lien
// vers le reste du réseau). Numéros de port LLDP ≠ ifIndex (101…104) :
// retrouvés par le nom du port.
func switchSimule() fauxNAS {
	f := fauxNAS{}
	f.pdu(oidSysName, gosnmp.OctetString, []byte("usw-pro-24"))
	f.pdu(oidSysDescr, gosnmp.OctetString, []byte("USW-Pro-24, 7.1.66"))
	f.pdu(oidLldpLocSubtype, gosnmp.Integer, 4)
	f.pdu(oidLldpLocChassis, gosnmp.OctetString, []byte{0x24, 0x5a, 0x4c, 0, 0, 1})
	for i := 1; i <= 4; i++ {
		n := strconv.Itoa(i)
		f.pdu(oidIfName+"."+n, gosnmp.OctetString, []byte("Port "+n))
		f.pdu(oidIfType+"."+n, gosnmp.Integer, 6)
		f.pdu(oidIfPhysAddress+"."+n, gosnmp.OctetString, []byte{0x24, 0x5a, 0x4c, 0, 0, byte(i + 1)})
		f.pdu(oidLldpLocPort+".3.10"+n, gosnmp.OctetString, []byte("Port "+n))
		f.pdu(oidBasePortIf+"."+n, gosnmp.Integer, i)
	}
	f.pdu(oidIfAlias+".1", gosnmp.OctetString, []byte("serveur proxmox"))
	// LLDP : port local 101 (= Port 1) → pve1 ; 102 (= Port 2) → usw-lite.
	f.pdu(oidLldpRem+".4.0.101.1", gosnmp.Integer, 4)
	f.pdu(oidLldpRem+".5.0.101.1", gosnmp.OctetString, []byte{0xbc, 0x24, 0x11, 0xaa, 0xbb, 0xcc})
	f.pdu(oidLldpRem+".6.0.101.1", gosnmp.Integer, 5)
	f.pdu(oidLldpRem+".7.0.101.1", gosnmp.OctetString, []byte("enp3s0"))
	f.pdu(oidLldpRem+".9.0.101.1", gosnmp.OctetString, []byte("pve1"))
	f.pdu(oidLldpRem+".12.0.101.1", gosnmp.OctetString, []byte{0x80 | 0x08, 0})
	f.pdu(oidLldpRemMan+".0.101.1.1.4.192.168.1.11", gosnmp.Integer, 2)
	f.pdu(oidLldpRem+".4.0.102.1", gosnmp.Integer, 4)
	f.pdu(oidLldpRem+".5.0.102.1", gosnmp.OctetString, []byte{0x24, 0x5a, 0x4c, 9, 9, 9})
	f.pdu(oidLldpRem+".6.0.102.1", gosnmp.Integer, 7)
	f.pdu(oidLldpRem+".7.0.102.1", gosnmp.OctetString, []byte("8"))
	f.pdu(oidLldpRem+".8.0.102.1", gosnmp.OctetString, []byte("Port 8"))
	f.pdu(oidLldpRem+".9.0.102.1", gosnmp.OctetString, []byte("usw-lite-8"))
	f.pdu(oidLldpRem+".12.0.102.1", gosnmp.OctetString, []byte{0x20, 0})
	// CDP : ifIndex 3 → cisco-2960.
	f.pdu(oidCdpCache+".3.3.1", gosnmp.Integer, 1)
	f.pdu(oidCdpCache+".4.3.1", gosnmp.OctetString, []byte{192, 168, 1, 4})
	f.pdu(oidCdpCache+".6.3.1", gosnmp.OctetString, []byte("cisco-2960"))
	f.pdu(oidCdpCache+".7.3.1", gosnmp.OctetString, []byte("GigabitEthernet0/1"))
	f.pdu(oidCdpCache+".9.3.1", gosnmp.OctetString, []byte{0, 0, 0, 0x28})
	// Table des MAC (Q-BRIDGE) : VLAN 10.
	f.pdu(oidDot1qFdbPort+".10.188.36.17.170.187.204", gosnmp.Integer, 1)
	f.pdu(oidDot1qFdbStatus+".10.188.36.17.170.187.204", gosnmp.Integer, 3)
	f.pdu(oidDot1qFdbPort+".10.36.90.76.0.0.2", gosnmp.Integer, 1) // le switch lui-même : self(4)
	f.pdu(oidDot1qFdbStatus+".10.36.90.76.0.0.2", gosnmp.Integer, 4)
	for i := 0; i < 40; i++ {
		idx := ".1.2.0.0.0." + strconv.Itoa(i/250) + "." + strconv.Itoa(i%250)
		f.pdu(oidDot1qFdbPort+idx, gosnmp.Integer, 4)
		f.pdu(oidDot1qFdbStatus+idx, gosnmp.Integer, 3)
	}
	// VLAN des ports (Q-BRIDGE) : ports 1 et 3 en accès VLAN 10, port 4
	// trunk (VLAN 1 non tagué, 10 et 20 tagués), port 2 sans PVID lu.
	for _, p := range [][2]int{{1, 10}, {3, 10}, {4, 1}} {
		f.pdu(oidDot1qPvid+"."+strconv.Itoa(p[0]), gosnmp.Gauge32, uint(p[1]))
	}
	f.pdu(oidDot1qStaticEgress+".1", gosnmp.OctetString, []byte{0x10})                // port 4
	f.pdu(oidDot1qStaticNonTags+".1", gosnmp.OctetString, []byte{0x10})               // non tagué
	f.pdu(oidDot1qStaticEgress+".10", gosnmp.OctetString, []byte{0x80 | 0x20 | 0x10}) // ports 1, 3, 4
	f.pdu(oidDot1qStaticNonTags+".10", gosnmp.OctetString, []byte{0x80 | 0x20})       // 1 et 3 non tagués
	f.pdu(oidDot1qStaticEgress+".20", gosnmp.OctetString, []byte{0x10})               // port 4 tagué
	return f
}

// series : séries d'un nom, sous forme « étiquette=valeur,… = valeur ».
func series(b *metrics.Batch, nom string) []string {
	var out []string
	for _, s := range b.Samples {
		if s.Name != nom {
			continue
		}
		var e []string
		for _, l := range s.Labels[:s.N] {
			e = append(e, l.Name+"="+l.Value)
		}
		out = append(out, strings.Join(e, ",")+" = "+strconv.FormatFloat(s.Value, 'f', -1, 64))
	}
	return out
}

func TestTopologieStandard(t *testing.T) {
	b := metrics.NewBatch(256, nil)
	Topologie(switchSimule(), b)
	attendus := map[string][]string{
		"mirador_topo_equipement_info": {"chassis=24:5a:4c:00:00:01,nom=usw-pro-24,description=USW-Pro-24, 7.1.66 = 1"},
		"mirador_topo_voisin_info": {
			"source=lldp,ifIndex=1,ifName=Port 1,chassis=bc:24:11:aa:bb:cc,port=enp3s0,port_desc=,nom=pve1,adresse=192.168.1.11 = 2",
			"source=lldp,ifIndex=2,ifName=Port 2,chassis=24:5a:4c:09:09:09,port=8,port_desc=Port 8,nom=usw-lite-8,adresse= = 1",
			"source=cdp,ifIndex=3,ifName=Port 3,chassis=cisco-2960,port=GigabitEthernet0/1,port_desc=,nom=cisco-2960,adresse=192.168.1.4 = 1",
		},
		"mirador_topo_mac_info":    {"ifIndex=1,ifName=Port 1,mac=bc:24:11:aa:bb:cc,vlan=10 = 1"},
		"mirador_topo_port_macs":   {"ifIndex=1,ifName=Port 1 = 1", "ifIndex=4,ifName=Port 4 = 40"},
		"mirador_topo_incomplet":   {" = 0"},
		"mirador_topo_port_vlan":   {"ifIndex=1,ifName=Port 1,vlan=10 = 1", "ifIndex=3,ifName=Port 3,vlan=10 = 1", "ifIndex=4,ifName=Port 4,vlan=1 = 1"},
		"mirador_topo_port_tagues": {"ifIndex=4,ifName=Port 4 = 2"},
	}
	for nom, att := range attendus {
		g := series(b, nom)
		if strings.Join(g, "\n") != strings.Join(att, "\n") {
			t.Errorf("%s :\n%s\nattendu :\n%s", nom, strings.Join(g, "\n"), strings.Join(att, "\n"))
		}
	}
	if p := series(b, "mirador_topo_port_info"); len(p) != 4 || p[0] != "ifIndex=1,ifName=Port 1,alias=serveur proxmox,type=6,mac=24:5a:4c:00:00:02 = 1" {
		t.Errorf("ports : %v", p)
	}
}

// LLDP-V2 seul, vieux équipement sans ifName (ifDescr), sans Q-BRIDGE
// (BRIDGE-MIB), sans rien du tout : aucune panne.
func TestTopologieAutresMIB(t *testing.T) {
	f := fauxNAS{}
	f.pdu(oidSysName, gosnmp.OctetString, []byte("vieux"))
	f.pdu(oidIfDescr+".7", gosnmp.OctetString, []byte("eth7"))
	f.pdu(oidIfType+".7", gosnmp.Integer, 6)
	f.pdu(oidLldpV2Rem+".5.0.7.1.1", gosnmp.Integer, 7)
	f.pdu(oidLldpV2Rem+".6.0.7.1.1", gosnmp.OctetString, []byte("nas"))
	f.pdu(oidLldpV2Rem+".8.0.7.1.1", gosnmp.OctetString, []byte("lan1"))
	f.pdu(oidLldpV2Rem+".10.0.7.1.1", gosnmp.OctetString, []byte("nas"))
	f.pdu(oidDot1dFdbPort+".0.17.50.1.2.3", gosnmp.Integer, 7)
	b := metrics.NewBatch(64, nil)
	Topologie(f, b)
	if v := series(b, "mirador_topo_voisin_info"); len(v) != 1 || !strings.HasPrefix(v[0], "source=lldp,ifIndex=7,ifName=eth7,chassis=nas,port=lan1") {
		t.Errorf("LLDP-V2 : %v", v)
	}
	if m := series(b, "mirador_topo_mac_info"); len(m) != 1 || m[0] != "ifIndex=7,ifName=eth7,mac=00:11:32:01:02:03,vlan= = 1" {
		t.Errorf("BRIDGE-MIB : %v", m)
	}
	b = metrics.NewBatch(8, nil)
	Topologie(fauxNAS{}, b)
	if g := series(b, "mirador_topo_incomplet"); len(g) != 1 {
		t.Errorf("équipement muet : %v", g)
	}
}

func TestConversionsTopologie(t *testing.T) {
	if capsLLDP([]byte{0x20 | 0x10 | 0x08, 0}) != CapSwitch|CapWiFi|CapRouteur || capsLLDP(nil) != 0 {
		t.Error("capsLLDP")
	}
	if capsCDP([]byte{0, 0, 0, 0x01 | 0x08 | 0x80}) != CapRouteur|CapSwitch|CapTelephone || capsCDP([]byte{1}) != 0 {
		t.Error("capsCDP")
	}
	if identifiant(5, []byte{1, 10, 0, 0, 1}) != "10.0.0.1" || identifiant(7, []byte("sw-1")) != "sw-1" || identifiantPort(3, []byte{1, 2, 3, 4, 5, 6}) != "01:02:03:04:05:06" {
		t.Error("identifiant")
	}
	if macIndex([]string{"0", "17", "34", "51", "68", "85"}) != "00:11:22:33:44:55" || macIndex([]string{"300", "0", "0", "0", "0", "0"}) != "" || mac(make([]byte, 6)) != "" {
		t.Error("macIndex")
	}
}

// Releveur : topologie au premier relevé seulement si le serveur la
// demande ; ensuite toutes les 5 min (relevé à 1 min : 1 sur 5).
func TestReleveurTopologie(t *testing.T) {
	for _, topo := range []bool{false, true} {
		var lots []*metrics.Batch
		ctx, fin := context.WithCancel(context.Background())
		sw := switchSimule()
		sw.pdu("1.3.6.1.2.1.1.3.0", gosnmp.TimeTicks, uint32(5))
		r := &Releveur{Cible: config.CibleSNMP{Machine: "sw", Prereglage: "standard", Intervalle: config.Duree(time.Hour), Topologie: topo},
			Envoyer: func(b *metrics.Batch) { lots = append(lots, b); fin() },
			Ouvrir:  func(config.CibleSNMP) (Source, func(), error) { return sw, func() {}, nil }}
		r.Tourner(ctx)
		if len(lots) != 1 {
			t.Fatalf("%d lots", len(lots))
		}
		if a := len(series(lots[0], "mirador_topo_voisin_info")) > 0; a != topo {
			t.Errorf("topologie demandée=%v, relevée=%v", topo, a)
		}
	}
	if n := max(1, int((periodeTopologie+time.Minute-1)/time.Minute)); n != 5 {
		t.Errorf("rythme à 1 min : %d", n)
	}
}

// Coût d'un relevé de topologie (SPEC § 214.6) : switch de 48 ports,
// 48 voisins LLDP, 1 000 MAC (20 par port, 40 ports). Fait toutes les
// 5 min seulement. Lancé à la main : MIRADOR_MESURE=1.
func TestCoutTopologie(t *testing.T) {
	if os.Getenv("MIRADOR_MESURE") == "" {
		t.Skip("mesure : MIRADOR_MESURE=1")
	}
	f := fauxNAS{}
	f.pdu(oidSysName, gosnmp.OctetString, []byte("sw-48"))
	f.pdu(oidLldpLocSubtype, gosnmp.Integer, 4)
	f.pdu(oidLldpLocChassis, gosnmp.OctetString, []byte{0x24, 0x5a, 0x4c, 0, 0, 1})
	for i := 1; i <= 48; i++ {
		n := strconv.Itoa(i)
		f.pdu(oidIfName+"."+n, gosnmp.OctetString, []byte("ge-0/0/"+n))
		f.pdu(oidIfType+"."+n, gosnmp.Integer, 6)
		f.pdu(oidIfPhysAddress+"."+n, gosnmp.OctetString, []byte{0x24, 0x5a, 0x4c, 0, 1, byte(i)})
		f.pdu(oidLldpLocPort+".3."+n, gosnmp.OctetString, []byte("ge-0/0/"+n))
		f.pdu(oidBasePortIf+"."+n, gosnmp.Integer, i)
		f.pdu(oidLldpRem+".4.0."+n+".1", gosnmp.Integer, 4)
		f.pdu(oidLldpRem+".5.0."+n+".1", gosnmp.OctetString, []byte{0x02, 0, 0, 0, 0, byte(i)})
		f.pdu(oidLldpRem+".7.0."+n+".1", gosnmp.OctetString, []byte("eth0"))
		f.pdu(oidLldpRem+".9.0."+n+".1", gosnmp.OctetString, []byte("voisin-"+n))
		f.pdu(oidDot1qPvid+"."+n, gosnmp.Gauge32, uint(10+i%4*10))
	}
	for v := 10; v <= 40; v += 10 { // 4 VLAN, ports 1 à 48 membres
		f.pdu(oidDot1qStaticEgress+"."+strconv.Itoa(v), gosnmp.OctetString, []byte{255, 255, 255, 255, 255, 255})
		f.pdu(oidDot1qStaticNonTags+"."+strconv.Itoa(v), gosnmp.OctetString, []byte{0x11, 0x11, 0x11, 0x11, 0x11, 0x11})
	}
	for i := 0; i < 1000; i++ {
		idx := ".1.0.0.0.0." + strconv.Itoa(i/250) + "." + strconv.Itoa(i%250)
		f.pdu(oidDot1qFdbPort+idx, gosnmp.Integer, 1+i/25)
		f.pdu(oidDot1qFdbStatus+idx, gosnmp.Integer, 3)
	}
	n := 0
	r := testing.Benchmark(func(tb *testing.B) {
		tb.ReportAllocs()
		for i := 0; i < tb.N; i++ {
			b := metrics.NewBatch(4096, nil)
			Topologie(f, b)
			n = len(b.Samples)
		}
	})
	t.Logf("relevé de topologie : %v, %d Kio alloués, %d séries", time.Duration(r.NsPerOp()), r.AllocedBytesPerOp()/1024, n)
}
