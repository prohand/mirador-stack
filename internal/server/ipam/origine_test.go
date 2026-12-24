// SPDX-License-Identifier: GPL-3.0-or-later

package ipam

import (
	"context"
	"fmt"
	"net/netip"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
)

var t0 = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

// Part d'une même origine (SPEC § 318) : une machine ne prend pas toute la
// place ; une autre peut encore faire connaître ses adresses.
func TestPartOrigine(t *testing.T) {
	ctx := context.Background()
	db := ouvrir(t)
	reg := Defaut()
	reg.Actif = true
	activer(t, db, reg)
	part := partOrigine(LimitesPour(0))
	tx, _ := db.Begin()
	for i := 0; i < part.Adresses; i++ {
		a := netip.AddrFrom4([4]byte{10, 99, byte(i >> 8), byte(i)})
		if _, err := tx.Exec(`INSERT INTO ipam_adresses(octets, mac, adresse, premiere, derniere, origine) VALUES (?, '', ?, ?, ?, 'bavarde')`,
			octets(a), a.String(), t0.Unix(), t0.Unix()); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	eVoisins := "max by (instance, site, adresse, mac) (last_over_time(mirador_voisin_info{interface!~\"" + interfacesVirtuelles + "\"}[" + fenetreVoisins + "]))"
	voisin := func(m, ip, mac string) alertes.Echantillon { return ech("instance", m, "adresse", ip, "mac", mac) }
	s := &Suivi{DB: db, Lecteur: fauxLecteur{eVoisins: {
		voisin("bavarde", "192.168.7.8", "aa:bb:cc:dd:ee:01"),
		voisin("bavarde", "192.168.7.9", "aa:bb:cc:dd:ee:02"), voisin("pc", "192.168.7.9", "aa:bb:cc:dd:ee:02")}}}
	if err := s.Tour(ctx, t0); err != nil {
		t.Fatal(err)
	}
	var l string
	_ = db.QueryRow(`SELECT group_concat(adresse || ' ' || origine) FROM ipam_adresses WHERE adresse LIKE '192.168.7.%'`).Scan(&l)
	if l != "192.168.7.9 pc" || !LireEtat(ctx, db).Plafond {
		t.Errorf("adresses ajoutées : %q", l)
	}
}

// Une adresse, des milliers de MAC : une seule lecture.
func BenchmarkMarquerConflits(b *testing.B) {
	as := make([]Adresse, 50_000)
	ip := netip.MustParseAddr("192.168.1.1")
	for i := range as {
		as[i] = Adresse{IP: ip, MAC: fmt.Sprint(i), Derniere: t0.Add(-time.Duration(i) * time.Second)}
	}
	for b.Loop() {
		marquerConflits(as)
	}
}

// Site d'un sous-réseau (SPEC § 319) : une machine seule ne le déplace pas.
func TestChoisirSite(t *testing.T) {
	sites := map[string]string{"col": "maison", "pc": "bureau"}
	for _, x := range []struct {
		nom  string
		a    reseauRange
		r    reseauTrouve
		veut string
	}{
		{"créé à la main", reseauRange{site: "maison", manuel: true}, reseauTrouve{site: "bureau"}, "maison"},
		{"nouveau", reseauRange{}, reseauTrouve{site: "bureau"}, "bureau"},
		{"une seule machine", reseauRange{site: "maison", origine: "col"}, reseauTrouve{site: "bureau", origine: "pc", sites: map[string]int{"bureau": 1}}, "maison"},
		{"machine du site encore là", reseauRange{site: "maison"}, reseauTrouve{site: "bureau", sites: map[string]int{"bureau": 3, "maison": 1}}, "maison"},
		{"site renommé", reseauRange{site: "ancien", origine: "col"}, reseauTrouve{site: "maison", origine: "pc", sites: map[string]int{"maison": 1}}, "maison"},
	} {
		if s := x.a.choisirSite(x.r, sites); s != x.veut {
			t.Errorf("%s : %q, attendu %q", x.nom, s, x.veut)
		}
	}
	if s := plusFrequent(map[string]int{"a": 1, "b": 2, "": 1}); s != "b" {
		t.Errorf("plus fréquent : %q", s)
	}
}
