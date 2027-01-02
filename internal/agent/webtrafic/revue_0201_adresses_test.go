// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import "testing"

// HAProxy : visiteurs en IPv6 (avec ou sans crochets) et IPv4 écrites en IPv6.
func TestHAProxyVisiteurIPv6(t *testing.T) {
	for client, ip := range map[string]string{
		"10.0.0.1:33317":             "10.0.0.1",
		"2001:db8::12:33317":         "2001:db8::12",
		"::ffff:192.168.1.5:52426":   "::ffff:192.168.1.5",
		"[2001:db8::12]:33317":       "2001:db8::12",
		"2001:db8:1:2:3:4:5:6:33317": "2001:db8:1:2:3:4:5:6",
	} {
		for _, suite := range []string{
			` [06/Feb/2026:12:14:14.655] http-in static/srv1 10/0/30/69/109 200 2750 - - ---- 1/1/1/1/0 0/0 {a.example} "GET /index.html HTTP/1.1"`,
			` [06/Feb/2026:12:14:14.655] tcp-443 tls/srv1 0/1/5230 9120 -- 2/2/1/1/0 0/0`,
		} {
			a := Analyseur{Serveur: "haproxy"}
			if r, ok := a.Analyser(client + suite); !ok || r.IP != ip {
				t.Errorf("%s%s : lue %v, adresse %q", client, suite, ok, r.IP)
			}
		}
	}
	for _, client := range []string{"unix:1", "web1:80", "12", ":80"} {
		a := Analyseur{Serveur: "haproxy"}
		if r, ok := a.Analyser(client + ` [06/Feb/2026:12:14:14.655] tcp-443 tls/srv1 0/1/5230 9120 -- 2/2/1/1/0 0/0`); ok {
			t.Errorf("%s : pas une adresse, lue %+v", client, r)
		}
	}
}

// Format réglé à la main : l'adresse du proxy ne remplace pas celle du
// visiteur, dans les deux ordres ; seule, elle sert.
func TestModeleAdresseDuProxy(t *testing.T) {
	for _, c := range []struct{ modele, ligne, ip string }{
		{`$remote_addr "$request" $status $realip_remote_addr`, `203.0.113.7 "GET / HTTP/1.1" 200 10.0.0.2`, "203.0.113.7"},
		{`$realip_remote_addr $remote_addr "$request" $status`, `10.0.0.2 203.0.113.7 "GET / HTTP/1.1" 200`, "203.0.113.7"},
		{`$realip_remote_addr "$request" $status`, `10.0.0.2 "GET / HTTP/1.1" 200`, "10.0.0.2"},
		{`%a "%r" %>s %{c}a`, `203.0.113.7 "GET / HTTP/1.1" 200 10.0.0.2`, "203.0.113.7"},
		{`%{c}a %a "%r" %>s`, `10.0.0.2 203.0.113.7 "GET / HTTP/1.1" 200`, "203.0.113.7"},
		{`%h %a "%r" %>s`, `poste.example 203.0.113.7 "GET / HTTP/1.1" 200`, "203.0.113.7"},
	} {
		m, err := CompilerModele(c.modele)
		if err != nil {
			t.Fatal(err)
		}
		if r, ok := m.Lire(c.ligne); !ok || r.IP != c.ip {
			t.Errorf("%s : adresse %q (lue %v), attendu %q", c.modele, r.IP, ok, c.ip)
		}
	}
}
