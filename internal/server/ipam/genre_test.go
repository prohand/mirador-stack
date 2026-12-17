// SPDX-License-Identifier: GPL-3.0-or-later

package ipam

import (
	"context"
	"net/netip"
	"strings"
	"testing"
	"time"
)

// Type d'un sous-réseau (SPEC § 229) : deviné d'après les IPv4 de la même
// interface, puis choisi à la main ; libellé de chaque adresse.
func TestGenreReseau(t *testing.T) {
	db := ouvrir(t)
	ctx := context.Background()
	reg := Defaut()
	reg.Actif = true
	activer(t, db, reg)
	p := parc()
	p[eAgents] = append(p[eAgents],
		// Deux VPS chez le même hébergeur (un seul : réseau pas gardé) :
		// IPv6 globale à côté d'une IPv4 publique → Internet.
		agent("web", "ovh", "eth0", "2001:db8:ffff:1::50", "64", "fa:16:3e:00:00:01"),
		agent("web2", "ovh", "eth0", "203.0.113.51", "24", "fa:16:3e:00:00:02"),
		agent("web2", "ovh", "eth0", "2001:db8:ffff:1::51", "64", "fa:16:3e:00:00:02"),
		// IPv6 seule sur l'interface : inconnu.
		agent("nas", "maison", "eth1", "2001:db8:aaaa::1", "64", ""),
		// IPv6 locale (fd00::/8) : LAN sans regarder.
		agent("nas", "maison", "eth0", "fd12:3456::12", "64", "00:11:32:00:00:8a"),
	)
	s := &Suivi{DB: db, Lecteur: p}
	t0 := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	if err := s.Tour(ctx, t0); err != nil {
		t.Fatal(err)
	}
	attendu := map[string]string{
		"192.168.10.0/24":       GenreLAN,
		"203.0.113.0/24":        GenreInternet,
		"2a01:db8:12:3450::/64": GenreLAN, // à côté de 192.168.10.10 (vmbr0 de pve1)
		"2001:db8:ffff:1::/64":  GenreInternet,
		"2001:db8:aaaa::/64":    "",
		"fd12:3456::/64":        GenreLAN,
	}
	d, err := Charger(ctx, db, reg, t0)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(d.Reseaux("")); n != len(attendu) {
		t.Errorf("%d sous-réseaux, attendu %d", n, len(attendu))
	}
	for _, r := range d.Reseaux("") {
		if g, ok := attendu[r.Prefixe.String()]; !ok || r.GenreAuto != g || r.Genre != "" {
			t.Errorf("%s : %q (choisi %q), attendu %q", r.Prefixe, r.GenreAuto, r.Genre, g)
		}
		// Même réponse sur la page du sous-réseau (lecture à part).
		det, err := LireDetail(ctx, db, reg, r.Prefixe, t0)
		if err != nil || det.GenreAuto != r.GenreAuto {
			t.Errorf("détail %s : %q %v", r.Prefixe, det.GenreAuto, err)
		}
	}
	expo := func(d *Donnees, ip string) string { return d.Exposition(netip.MustParseAddr(ip)) }
	for ip, e := range map[string]string{
		"192.168.10.10":        ExpoPrivee,
		"fd12:3456::12":        ExpoPrivee,
		"2a01:db8:12:3450::10": ExpoGlobale,  // IPv6 du LAN : pas « publique »
		"2001:db8:ffff:1::50":  ExpoPublique, // VPS
		"2001:db8:aaaa::1":     ExpoPublique, // inconnu : comme avant
		"203.0.113.50":         ExpoPublique, // VPS (IPv4)
	} {
		if g := expo(d, ip); g != e {
			t.Errorf("%s : %s, attendu %s", ip, g, e)
		}
	}
	// Choix à la main : DMZ l'emporte sur la devinette ; « automatique »
	// le retire. Valeur inconnue refusée.
	lan6 := netip.MustParsePrefix("2a01:db8:12:3450::/64")
	if err := EcrireGenre(ctx, db, lan6, GenreDMZ, "admin", t0); err != nil {
		t.Fatal(err)
	}
	if err := EcrireGenre(ctx, db, lan6, "wan", "admin", t0); err != ErrGenre {
		t.Errorf("valeur inconnue : %v", err)
	}
	d, _ = Charger(ctx, db, reg, t0)
	if r, _ := d.ReseauDe(netip.MustParseAddr("2a01:db8:12:3450::10")); r.Genre != GenreDMZ || r.GenreEffectif() != GenreDMZ || r.GenreAuto != GenreLAN {
		t.Errorf("choisi : %+v", r)
	}
	if g := expo(d, "2a01:db8:12:3450::10"); g != ExpoPublique {
		t.Errorf("DMZ : %s", g)
	}
	if err := EcrireGenre(ctx, db, lan6, "", "admin", t0); err != nil {
		t.Fatal(err)
	}
	d, _ = Charger(ctx, db, reg, t0)
	if g := expo(d, "2a01:db8:12:3450::10"); g != ExpoGlobale {
		t.Errorf("revenu en automatique : %s", g)
	}
}

// Égalité LAN / Internet : Internet (le plus prudent).
func TestDevinerEgalite(t *testing.T) {
	p := netip.MustParsePrefix("2001:db8::/64")
	dedans := []Adresse{{Machine: "a", Iface: "eth0"}, {Machine: "b", Iface: "eth0"}, {Machine: "a", Iface: "eth0"}}
	v4 := map[cleIface][]netip.Addr{
		{"a", "eth0"}: {netip.MustParseAddr("10.0.0.1")},
		{"b", "eth0"}: {netip.MustParseAddr("198.51.100.1")},
	}
	if g := deviner(p, dedans, v4); g != GenreInternet {
		t.Errorf("égalité : %q", g)
	}
	if g := deviner(netip.MustParsePrefix("198.51.100.0/24"), nil, nil); g != GenreInternet {
		t.Errorf("IPv4 publique : %q", g)
	}
}

// Page d'un sous-réseau IPv6 globale (SPEC § 229) : le grand parc avec des
// IPv6 globales au lieu de locales (50 machines par /64) ; une requête de
// plus pour les IPv4 des mêmes interfaces.
func BenchmarkDetailIPv6Globale(b *testing.B) {
	db := ouvrir(b)
	reg := Defaut()
	reg.Actif = true
	activer(b, db, reg)
	l := grandParc()
	ag := l[eAgents]
	for i := range ag {
		if ip := ag[i].Etiquettes.Get("adresse"); strings.HasPrefix(ip, "fd00:") {
			ag[i] = agent(ag[i].Etiquettes.Get("instance"), "site", "eth0", "2001:db8"+strings.TrimPrefix(ip, "fd00"), "64", ag[i].Etiquettes.Get("mac"))
		}
	}
	s := &Suivi{DB: db, Lecteur: l}
	t0 := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	if err := s.Tour(context.Background(), t0); err != nil {
		b.Fatal(err)
	}
	p := netip.MustParsePrefix("2001:db8:3::/64")
	if d, err := LireDetail(context.Background(), db, reg, p, t0); err != nil || d.GenreAuto != GenreLAN || len(d.Adresses) != 50 {
		b.Fatalf("%v %q %d", err, d.GenreAuto, len(d.Adresses))
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := LireDetail(context.Background(), db, reg, p, t0); err != nil {
			b.Fatal(err)
		}
	}
}
