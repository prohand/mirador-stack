// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"encoding/binary"
	"net"
	"net/netip"
	"testing"
	"time"

	"mirador-stack/internal/agent/journal"
	"mirador-stack/internal/agent/metrics"
)

// fauxService répond sur 127.0.0.1 ; nil : pas de réponse.
func fauxService(t testing.TB, repondre func(q []byte) []byte) string {
	t.Helper()
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	go func() {
		b := make([]byte, 1024)
		for {
			n, de, err := c.ReadFrom(b)
			if err != nil {
				return
			}
			if r := repondre(b[:n]); r != nil {
				_, _ = c.WriteTo(r, de)
			}
		}
	}()
	return c.LocalAddr().String()
}

// chronyFaux : suivi de l'adresse ip (zéro : ref seule), nommée nom (vide :
// chrony 3, qui ne connaît pas la question).
func chronyFaux(ref string, ip netip.Addr, nom string) func([]byte) []byte {
	return func(q []byte) []byte {
		cmd := binary.BigEndian.Uint16(q[4:])
		r := make([]byte, enteteReponseChrony, 400)
		r[0], r[1] = 6, 2
		copy(r[4:6], q[4:6])
		copy(r[16:20], q[8:12])
		switch cmd {
		case chronySuivi:
			binary.BigEndian.PutUint16(r[6:], 5)
			corps := make([]byte, 76)
			copy(corps, ref)
			if ip.Is4() {
				a := ip.As4()
				copy(corps[4:], a[:])
				corps[21] = 1
			} else if ip.Is6() {
				a := ip.As16()
				copy(corps[4:], a[:])
				corps[21] = 2
			}
			return append(r, corps...)
		case chronyNomSource:
			if nom == "" {
				binary.BigEndian.PutUint16(r[6:], 1)
				binary.BigEndian.PutUint16(r[8:], 3) // commande refusée
				return r
			}
			binary.BigEndian.PutUint16(r[6:], 19)
			return append(r, append([]byte(nom), make([]byte, 256-len(nom))...)...)
		}
		return nil
	}
}

func TestServeurChrony(t *testing.T) {
	v4, v6 := netip.MustParseAddr("192.0.2.7"), netip.MustParseAddr("2001:db8::7")
	for _, c := range []struct {
		quoi, ref string
		ip        netip.Addr
		nom, att  string
	}{
		{"nom", "\xc0\x00\x02\x07", v4, "ntp.example.org", "ntp.example.org"},
		{"chrony 3", "\xc0\x00\x02\x07", v4, "", "192.0.2.7"},
		{"IPv6", "\x01\x02\x03\x04", v6, "", "2001:db8::7"},
		{"récepteur", "GPS\x00", netip.Addr{}, "", "GPS"},
		{"rien", "\x00\x00\x00\x00", netip.Addr{}, "", ""},
		{"horloge de la machine", "\x7f\x7f\x01\x01", netip.Addr{}, "", ""},
		{"caractères de contrôle", "\x01\x02\x03\x04", v4, "ntp\x1b[31m\n", "ntp[31m"},
	} {
		if s, ok, err := serveurChrony(fauxService(t, chronyFaux(c.ref, c.ip, c.nom))); err != nil || s != c.att || !ok {
			t.Errorf("%s : %q %v %v, attendu %q", c.quoi, s, ok, err, c.att)
		}
	}
}

// ntpdFaux : variables par association.
func ntpdFaux(vars map[uint16]string) func([]byte) []byte {
	return func(q []byte) []byte {
		if len(q) < 12 {
			return nil
		}
		r := make([]byte, 12)
		copy(r, q[:12])
		r[1] = 0x82
		v, ok := vars[binary.BigEndian.Uint16(q[6:])]
		if !ok || v == "" {
			r[1] = 0xc2 // erreur
			return r
		}
		binary.BigEndian.PutUint16(r[10:], uint16(len(v)))
		return append(r, v...)
	}
}

func TestServeurNTPD(t *testing.T) {
	for _, c := range []struct {
		quoi string
		vars map[uint16]string
		att  string
	}{
		{"nom", map[uint16]string{0: "peer=4021, refid=192.0.2.7", 4021: `srchost="ntp.example.org"`}, "ntp.example.org"},
		{"adresse", map[uint16]string{0: "peer=4021,\r\nrefid=192.0.2.7", 4021: "srcadr=192.0.2.7"}, "192.0.2.7"},
		{"aucun", map[uint16]string{0: "peer=0, refid=INIT"}, ""},
		{"récepteur", map[uint16]string{0: "peer=9, refid=.PPS.", 9: "srcadr=127.127.22.0"}, "PPS"},
	} {
		if s, err := serveurNTPD(fauxService(t, ntpdFaux(c.vars))); err != nil || s != c.att {
			t.Errorf("%s : %q %v, attendu %q", c.quoi, s, err, c.att)
		}
	}
}

func TestServeurDeTempsAbsent(t *testing.T) {
	muet := fauxService(t, func([]byte) []byte { return nil })
	debut := time.Now()
	if s, v, _ := serveurDeTemps(muet, muet); s != "" || v != "" {
		t.Errorf("%q %q", s, v)
	}
	if d := time.Since(debut); d > 3*time.Second {
		t.Errorf("attente de %s", d)
	}
	ntp := fauxService(t, ntpdFaux(map[uint16]string{0: "peer=0, refid=INIT"}))
	if s, _, _ := serveurDeTemps(muet, ntp); s != "ntpd" {
		t.Errorf("ntpd pas reconnu : %q", s)
	}
}

// Réponses abîmées : une erreur, jamais une panique.
func FuzzServeurDeTemps(f *testing.F) {
	f.Add([]byte{6, 2, 0, 0, 0, 33, 0, 5})
	f.Add([]byte{0x16, 0x82, 0, 1, 0, 0, 0, 0, 0, 0, 0xff, 0xff, 'p', '='})
	f.Fuzz(func(t *testing.T, r []byte) {
		if len(r) > 1000 {
			return
		}
		a, b := net.Pipe()
		defer a.Close()
		go func() {
			defer b.Close()
			q := make([]byte, 400)
			if _, err := b.Read(q); err == nil && len(r) > 0 {
				_, _ = b.Write(r)
			}
		}()
		if len(r) > 0 && r[0] == 6 {
			_, _ = demandeChrony(a, chronySuivi, 5, nil)
		} else {
			_, _ = variablesNTPD(a, 1, 0, "peer")
		}
	})
}

func TestReleveHeureWindows(t *testing.T) {
	evt := func(id uint16, source string) journal.EvenementCourt {
		return journal.EvenementCourt{ID: id, XML: `<Event xmlns="http://schemas.microsoft.com/win/2004/08/events/event"><System><EventID>35</EventID></System><EventData Name="TMP_EVENT_TIME_SOURCE_CHOSEN"><Data Name="TimeSource">` + source + `</Data><Data Name="CurrentStratumNumber">3</Data></EventData></Event>`}
	}
	bon := evt(35, "time.windows.com,0x9 (ntp.m|0x9|0.0.0.0:123-&gt;192.0.2.1:123)")
	rate := journal.EvenementCourt{ID: 36, XML: `<Event><EventData Name="TMP_EVENT_TIME_SOURCE_NONE"><Data Name="UnsynchronizedTimeSeconds">86400</Data></EventData></Event>`}
	ntp := reglagesHeureWindows{Type: "NTP", NtpServer: "ntp.example.org,0x9 autre.example.org,0x8"}
	for _, c := range []struct {
		quoi string
		g    reglagesHeureWindows
		evts []journal.EvenementCourt
		att  releveHeure
	}{
		{"à l'heure", ntp, []journal.EvenementCourt{bon, rate}, releveHeure{true, true, "w32time", "time.windows.com"}},
		{"un jour sans réponse", ntp, []journal.EvenementCourt{rate, rate, bon}, releveHeure{true, false, "w32time", "time.windows.com"}},
		{"jamais", ntp, []journal.EvenementCourt{rate}, releveHeure{true, false, "w32time", "ntp.example.org"}},
		{"domaine", reglagesHeureWindows{Type: "NT5DS", NtpServer: "time.windows.com,0x9"}, []journal.EvenementCourt{evt(37, "dc1.example.org (ntp.d|0x0|0.0.0.0:123-&gt;192.0.2.2:123)")}, releveHeure{true, true, "w32time", "dc1.example.org"}},
		{"journal vidé", ntp, nil, releveHeure{false, false, "w32time", "ntp.example.org"}},
		{"domaine, journal vidé", reglagesHeureWindows{Type: "NT5DS", NtpServer: "time.windows.com,0x9"}, nil, releveHeure{false, false, "w32time", ""}},
		{"NoSync", reglagesHeureWindows{Type: "NoSync"}, []journal.EvenementCourt{bon}, releveHeure{true, false, "w32time", ""}},
		{"service désactivé", reglagesHeureWindows{Type: "NTP", Desactive: true}, []journal.EvenementCourt{bon}, releveHeure{true, false, "w32time", ""}},
	} {
		if r := releveHeureWindows(c.g, c.evts); r != c.att {
			t.Errorf("%s : %+v, attendu %+v", c.quoi, r, c.att)
		}
	}
}

func TestSeriesHeure(t *testing.T) {
	b := metrics.NewBatch(8, nil)
	releveHeure{Service: "w32time"}.ajouter(b) // état pas su : aucune série d'état, donc aucune alerte
	releveHeure{EtatConnu: true, OK: true, Service: "chrony", Serveur: "ntp.example.org"}.ajouter(b)
	releveHeure{EtatConnu: true}.ajouter(b)
	var noms []string
	for _, s := range b.Samples {
		noms = append(noms, s.Name)
	}
	if len(noms) != 4 || noms[0] != "mirador_heure_source_info" || noms[1] != "mirador_heure_synchronisee" || b.Samples[2].N != 2 || b.Samples[3].Value != 0 {
		t.Errorf("%v", noms)
	}
}

// Coût d'une question à chrony (deux allers-retours sur la machine).
func BenchmarkServeurChrony(b *testing.B) {
	adresse := fauxService(b, chronyFaux("\xc0\x00\x02\x07", netip.MustParseAddr("192.0.2.7"), "ntp.example.org"))
	b.ReportAllocs()
	for b.Loop() {
		if s, _, err := serveurChrony(adresse); err != nil || s == "" {
			b.Fatal(s, err)
		}
	}
}

// SPEC § 468 : chrony dit lui-même s'il est à l'heure. Suivi réel de la
// version 6 : référence (4), adresse (20), strate (2), « leap status » (2).
func TestChronyALHeure(t *testing.T) {
	v4 := netip.MustParseAddr("192.0.2.7")
	avec := func(leap uint16, ref string, ip netip.Addr) func([]byte) []byte {
		f := chronyFaux(ref, ip, "")
		return func(q []byte) []byte {
			r := f(q)
			if binary.BigEndian.Uint16(q[4:]) == chronySuivi {
				binary.BigEndian.PutUint16(r[enteteReponseChrony+26:], leap)
			}
			return r
		}
	}
	for _, x := range []struct {
		quoi string
		f    func([]byte) []byte
		ok   bool
	}{
		{"suit un serveur", avec(0, "\xc0\x00\x02\x07", v4), true},
		{"seconde intercalaire annoncée", avec(1, "\xc0\x00\x02\x07", v4), true},
		{"pas à l'heure", avec(chronyPasALHeure, "\xc0\x00\x02\x07", v4), false},
		{"sa propre horloge", avec(0, "\x7f\x7f\x01\x01", netip.Addr{}), false},
	} {
		if s, _, ok := serveurDeTemps(fauxService(t, x.f), "127.0.0.1:1"); s != "chrony" || ok != x.ok {
			t.Errorf("%s : %q %v", x.quoi, s, ok)
		}
	}
}
