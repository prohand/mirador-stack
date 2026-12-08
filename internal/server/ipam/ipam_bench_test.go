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

// grandParc : 500 machines × 4 adresses (3 IPv4 dans 30 sous-réseaux /24,
// 1 IPv6) et 200 appareils UniFi : 2 200 adresses, mesure du coût d'un
// relevé et des pages (SPEC § 158).
func grandParc() fauxLecteur {
	var ag, uf []alertes.Echantillon
	for i := range 500 {
		inst := fmt.Sprintf("m%03d", i)
		for j := range 3 {
			ip := fmt.Sprintf("10.%d.%d.%d", j, i%10, 10+i/10)
			ag = append(ag, agent(inst, "site", fmt.Sprintf("eth%d", j), ip, "24", fmt.Sprintf("02:00:00:%02x:%02x:%02x", j, i/256, i%256)))
		}
		ag = append(ag, agent(inst, "site", "eth0", fmt.Sprintf("fd00:%d::%x", i%10, 100+i), "64", fmt.Sprintf("02:00:00:00:%02x:%02x", i/256, i%256)))
	}
	for i := range 200 {
		uf = append(uf, ech("name", fmt.Sprintf("ap%03d", i), "ip", fmt.Sprintf("10.0.%d.%d", i%10, 200+i/10), "mac", fmt.Sprintf("74:83:c2:00:%02x:%02x", i/256, i%256), "site_name", "site"))
	}
	return fauxLecteur{eAgents: ag, eUniFi: uf}
}

func preparer(b *testing.B) (*Suivi, Reglages, time.Time) {
	db := ouvrir(b)
	reg := Defaut()
	reg.Actif = true
	activer(b, db, reg)
	s := &Suivi{DB: db, Lecteur: grandParc()}
	t0 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	if err := s.Tour(context.Background(), t0); err != nil {
		b.Fatal(err)
	}
	return s, reg, t0
}

// Relevé de fond (toutes les 5 min), adresses déjà connues : le cas courant.
func BenchmarkTour(b *testing.B) {
	s, _, t0 := preparer(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if err := s.Tour(context.Background(), t0.Add(time.Duration(i+1)*Rythme)); err != nil {
			b.Fatal(err)
		}
	}
}

// Page « Adresses IP » (liste des sous-réseaux, résumé, à regarder).
func BenchmarkCharger(b *testing.B) {
	s, reg, t0 := preparer(b)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		d, err := Charger(context.Background(), s.DB, reg, t0)
		if err != nil {
			b.Fatal(err)
		}
		_, _, _ = d.Reseaux(""), d.Resume(), d.ARegarder()
	}
}

// Page d'un sous-réseau /24.
func BenchmarkDetail(b *testing.B) {
	s, reg, t0 := preparer(b)
	p := netip.MustParsePrefix("10.0.3.0/24")
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := LireDetail(context.Background(), s.DB, reg, p, t0); err != nil {
			b.Fatal(err)
		}
	}
}

// Relevé de l'étape 2 (SPEC § 163) : le grand parc, plus 1 000 voisins
// (dont 500 machines déjà connues), 30 étendues et 600 baux Leazone,
// 500 adresses vues par le ping. Adresses déjà connues : le cas courant.
func BenchmarkTourEtape2(b *testing.B) {
	l := grandParc()
	for i := range 1000 {
		ip := fmt.Sprintf("10.0.%d.%d", i%10, 10+i/10)
		mac := fmt.Sprintf("02:00:00:00:%02x:%02x", i/256, i%256)
		if i >= 500 { // appareils sans agent
			ip = fmt.Sprintf("10.1.%d.%d", i%10, 150+(i-500)/10)
			mac = fmt.Sprintf("3c:22:fb:00:%02x:%02x", i/256, i%256)
		}
		l[eVoisins] = append(l[eVoisins], ech("site", "site", "adresse", ip, "mac", mac))
	}
	for j := range 3 {
		for i := range 10 {
			l[eEtendues] = append(l[eEtendues], ech("reseau", fmt.Sprintf("10.%d.%d.0/24", j, i), "nom", fmt.Sprintf("vlan%d%d", j, i), "vlan", fmt.Sprint(10*j+i+1), "debut", fmt.Sprintf("10.%d.%d.100", j, i), "fin", fmt.Sprintf("10.%d.%d.250", j, i)))
		}
	}
	for i := range 600 {
		l[eBaux] = append(l[eBaux], ech("adresse", fmt.Sprintf("10.2.%d.%d", i%10, 100+i/10), "mac", fmt.Sprintf("aa:bb:cc:00:%02x:%02x", i/256, i%256), "nom", fmt.Sprintf("client%03d", i)))
	}
	for i := range 500 {
		l[ePing] = append(l[ePing], ech("adresse", fmt.Sprintf("10.0.%d.%d", i%10, 10+i/10)))
	}
	db := ouvrir(b)
	reg := Defaut()
	reg.Actif, reg.Ping = true, true
	activer(b, db, reg)
	s := &Suivi{DB: db, Lecteur: l}
	t0 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	if err := s.Tour(context.Background(), t0); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if err := s.Tour(context.Background(), t0.Add(time.Duration(i+1)*Rythme)); err != nil {
			b.Fatal(err)
		}
	}
}

// Choix du nom (SPEC § 164) : 3 600 vues (2 200 adresses, 1 000 voisins,
// 600 baux nommés, dont 300 aussi nommés par UniFi). Mesure le surcoût du
// tour (une carte passagère).
func BenchmarkChoisirNoms(b *testing.B) {
	modele := make([]vue, 0, 3600)
	for i := range 2200 {
		modele = append(modele, vue{ip: netip.MustParseAddr(fmt.Sprintf("10.0.%d.%d", i/250, i%250+1)), mac: fmt.Sprintf("02:00:00:00:%02x:%02x", i/256, i%256), source: SourceAgent})
	}
	for i := range 1000 {
		modele = append(modele, vue{ip: netip.MustParseAddr(fmt.Sprintf("10.1.%d.%d", i/250, i%250+1)), mac: fmt.Sprintf("3c:22:fb:00:%02x:%02x", i/256, i%256), source: SourceVoisin})
	}
	for i := range 600 {
		ip, mac := netip.MustParseAddr(fmt.Sprintf("10.2.%d.%d", i/250, i%250+1)), fmt.Sprintf("aa:bb:cc:00:%02x:%02x", i/256, i%256)
		modele = append(modele, vue{ip: ip, mac: mac, nom: fmt.Sprint("client", i), source: SourceDHCP, genre: genreBail})
		if i < 300 {
			modele = append(modele, vue{ip: ip, mac: mac, nom: fmt.Sprint("Alias ", i), source: SourceUniFi, genre: genreAlias})
		}
	}
	vues := make([]vue, len(modele))
	b.ReportAllocs()
	for b.Loop() {
		copy(vues, modele)
		choisirNoms(vues, PrioriteUniFi)
	}
}
