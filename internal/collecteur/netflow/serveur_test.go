// SPDX-License-Identifier: GPL-3.0-or-later

package netflow

import (
	"context"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/protocole"
)

// horloge : heure des essais, avancée à la main.
type horloge struct {
	mu sync.Mutex
	t  time.Time
}

func (h *horloge) maintenant() time.Time   { h.mu.Lock(); defer h.mu.Unlock(); return h.t }
func (h *horloge) avancer(d time.Duration) { h.mu.Lock(); h.t = h.t.Add(d); h.mu.Unlock() }

// sortieTest : résumés reçus du serveur.
type sortieTest struct {
	mu sync.Mutex
	rs []protocole.TraficResume
}

func (s *sortieTest) ajouter(r protocole.TraficResume) {
	s.mu.Lock()
	s.rs = append(s.rs, r)
	s.mu.Unlock()
}
func (s *sortieTest) lire() []protocole.TraficResume {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]protocole.TraficResume(nil), s.rs...)
}

func paquetTest() []byte {
	return paquetV5(0, fluxV5{"192.168.1.20", "93.184.216.34", 1500, 50000, 443, 6})
}

// Écoute : jamais publique ni « toutes les adresses » (même règle que le
// syslog du collecteur).
func TestEcouteRefusee(t *testing.T) {
	for _, e := range []string{"0.0.0.0:2055", "203.0.113.5:2055", "127.0.0.1:2055", "[::]:2055", "pas-une-adresse"} {
		if _, err := Nouveau(Options{Ecoute: e}); err == nil {
			t.Errorf("écoute %s acceptée", e)
		}
	}
	if _, err := Nouveau(Options{Ecoute: "192.168.1.10:2055", Exportateurs: []config.Exportateur{{Adresse: "192.168.1.1", Machine: "fw"}}}); err != nil {
		t.Error(err)
	}
}

// Source inconnue, taille, débit, version, malformé : refusés et comptés ;
// un paquet accepté est compté pour son équipement.
func TestRefus(t *testing.T) {
	h := &horloge{t: t0}
	s, err := Nouveau(Options{Ecoute: "192.168.1.10:2055", Exportateurs: []config.Exportateur{{Adresse: "192.168.1.1", Machine: "fw"}},
		Debit: 1, Rafale: 3, Maintenant: h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	fw, intrus := ip("192.168.1.1"), ip("192.168.1.66")
	p := paquetTest()
	s.recevoir(intrus, p, nil)
	s.recevoir(fw, make([]byte, MaxPaquet+1), nil)
	for i := 0; i < 5; i++ { // rafale de 3, puis débit de 1/s
		s.recevoir(fw, p, nil)
	}
	h.avancer(time.Second)
	s.recevoir(fw, p, nil) // un jeton revenu
	h.avancer(time.Second)
	s.recevoir(fw, []byte{0, 10, 0}, nil) // IPFIX : refusé
	h.avancer(time.Second)
	s.recevoir(fw, p[:30], nil) // tronqué
	e := s.Etat()
	attendu := map[string]uint64{RefusSource: 1, RefusTaille: 1, RefusDebit: 2, RefusVersion: 1, RefusMalforme: 1}
	for m, n := range attendu {
		if e.Refus[m] != n {
			t.Errorf("refus %s : %d (attendu %d)", m, e.Refus[m], n)
		}
	}
	if e.Paquets["fw"] != 4 || e.Flux["fw"] != 4 || e.Comptes != 4 {
		t.Errorf("acceptés : %d paquets, %d flux, %d comptés", e.Paquets["fw"], e.Flux["fw"], e.Comptes)
	}
}

// De bout en bout : un vrai socket UDP, l'exportateur envoie, le résumé de
// la minute sort ; l'intrus (autre adresse de la boucle locale) est refusé.
func TestServeurUDP(t *testing.T) {
	ancien := adresseAutorisee
	adresseAutorisee = func(netip.Addr) bool { return true }
	defer func() { adresseAutorisee = ancien }()
	h := &horloge{t: t0}
	var sortie sortieTest
	s, err := Nouveau(Options{Ecoute: "127.0.0.1:0", Exportateurs: []config.Exportateur{{Adresse: "127.0.0.1", Machine: "fw"}},
		Maintenant: h.maintenant, Sortie: sortie.ajouter})
	if err != nil {
		t.Fatal(err)
	}
	ctx, fin := context.WithCancel(context.Background())
	fini := make(chan error)
	go func() { fini <- s.Tourner(ctx) }()
	select {
	case <-s.Pret():
	case <-time.After(5 * time.Second):
		t.Fatal("écoute pas ouverte")
	}
	dest := s.Adresse().(*net.UDPAddr)
	envoyer := func(depuis string, p []byte) {
		c, err := net.DialUDP("udp", &net.UDPAddr{IP: net.ParseIP(depuis)}, dest)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if _, err := c.Write(p); err != nil {
			t.Fatal(err)
		}
	}
	modele := (&v9{source: 1}).modele(256, modeleV4).octets()
	donnees := (&v9{source: 1}).donnees(256, enregistrementV4("192.168.1.20", "8.8.8.8", 300, 40000, 53, 17),
		enregistrementV4("8.8.8.8", "192.168.1.20", 900, 53, 40000, 17)).octets()
	envoyer("127.0.0.1", modele)
	envoyer("127.0.0.1", donnees)
	envoyer("127.0.0.2", donnees) // intrus
	attendre(t, func() bool { e := s.Etat(); return e.Comptes == 2 && e.Refus[RefusSource] == 1 })
	if !s.Ouverte() || s.Etat().Modeles != 1 {
		t.Errorf("ouverte %v, %d modèles", s.Ouverte(), s.Etat().Modeles)
	}
	// Fin de la minute : le résumé sort tout seul (vérification toutes les 2 s).
	h.avancer(time.Minute)
	attendre(t, func() bool { return len(sortie.lire()) == 1 })
	r := sortie.lire()[0]
	if err := r.Valider(); err != nil {
		t.Fatal(err)
	}
	if l := ligne(r, "lan", "192.168.1.20"); r.Exportateur != "fw" || l == nil || l.Recu != 900 || l.Envoye != 300 {
		t.Errorf("résumé : %+v", r)
	}
	if l := ligne(r, "service", "udp/53"); l == nil {
		t.Error("service udp/53 absent")
	}
	fin()
	select {
	case err := <-fini:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("écoute pas arrêtée")
	}
	if s.Ouverte() {
		t.Error("écoute toujours marquée ouverte")
	}
}

func attendre(t *testing.T, ok func() bool) {
	t.Helper()
	for fin := time.Now().Add(5 * time.Second); time.Now().Before(fin); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("délai dépassé")
}

// BenchmarkFlux : coût d'un flux décodé (v9, 20 flux par paquet, comme
// OPNsense) et agrégé, adresses variées (200 PC, 5 000 adresses publiques).
//
//	go test ./internal/collecteur/netflow/ -run '^$' -bench Flux -benchmem
func BenchmarkFlux(b *testing.B) {
	s, _ := Nouveau(Options{Ecoute: "192.168.1.10:2055", Exportateurs: []config.Exportateur{{Adresse: "192.168.1.1", Machine: "fw"}},
		Debit: 1e9, Rafale: 1e9})
	fw := ip("192.168.1.1")
	s.recevoir(fw, (&v9{source: 1}).modele(256, modeleV4).octets(), nil)
	var paquets [][]byte
	for i := 0; i < 250; i++ {
		var enr [][]byte
		for j := 0; j < 20; j++ {
			k := i*20 + j
			loc := netip.AddrFrom4([4]byte{192, 168, 1, byte(k % 200)}).String()
			pub := netip.AddrFrom4([4]byte{93, 184, byte(k >> 8), byte(k)}).String()
			if j%2 == 0 {
				enr = append(enr, enregistrementV4(loc, pub, uint32(k), 40000, 443, 6))
			} else {
				enr = append(enr, enregistrementV4(pub, loc, uint32(k), 443, 40000, 6))
			}
		}
		paquets = append(paquets, (&v9{source: 1}).donnees(256, enr...).octets())
	}
	var flux []Flux
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		flux = s.recevoir(fw, paquets[i%len(paquets)], flux[:0])
	}
	b.StopTimer()
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*20), "ns/flux")
}

// BenchmarkPaquetUDP : chemin complet d'un paquet v9 de 20 flux, appels
// système compris (envoi et réception sur la boucle locale, dans le même
// processus : borne haute du coût réel).
//
//	go test ./internal/collecteur/netflow/ -run '^$' -bench PaquetUDP -benchmem
func BenchmarkPaquetUDP(b *testing.B) {
	ancien := adresseAutorisee
	adresseAutorisee = func(netip.Addr) bool { return true }
	defer func() { adresseAutorisee = ancien }()
	s, _ := Nouveau(Options{Ecoute: "127.0.0.1:0", Exportateurs: []config.Exportateur{{Adresse: "127.0.0.1", Machine: "fw"}},
		Debit: 1e9, Rafale: 1e9})
	ctx, fin := context.WithCancel(context.Background())
	defer fin()
	go func() { _ = s.Tourner(ctx) }()
	<-s.Pret()
	c, err := net.DialUDP("udp", nil, s.Adresse().(*net.UDPAddr))
	if err != nil {
		b.Fatal(err)
	}
	defer c.Close()
	_, _ = c.Write((&v9{source: 1}).modele(256, modeleV4).octets())
	var enr [][]byte
	for j := 0; j < 20; j++ {
		enr = append(enr, enregistrementV4(netip.AddrFrom4([4]byte{192, 168, 1, byte(j)}).String(), "93.184.216.34", 1000, 40000, 443, 6))
	}
	p := (&v9{source: 1}).donnees(256, enr...).octets()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = c.Write(p)
		if i%64 == 63 { // laisser la lecture suivre (pas de pertes dans le tampon du noyau)
			suivre(s, uint64(i))
		}
	}
	suivre(s, uint64(b.N))
}

// suivre : attend (1 s au plus) que n paquets aient été lus.
func suivre(s *Serveur, n uint64) {
	for fin := time.Now().Add(time.Second); s.Etat().Paquets["fw"] < n && time.Now().Before(fin); {
		time.Sleep(10 * time.Microsecond)
	}
}

// Un paquet qui fait tomber le décodeur sur une erreur (SPEC § 557) : perdu,
// le suivant est compté.
func TestPaquetFatal(t *testing.T) {
	s, err := Nouveau(Options{Ecoute: "192.168.1.10:2055", Exportateurs: []config.Exportateur{{Adresse: "192.168.1.1", Machine: "fw"}, {Adresse: "192.168.1.2", Machine: "fw2"}},
		Debit: 10, Rafale: 10})
	if err != nil {
		t.Fatal(err)
	}
	s.exportateurs[ip("192.168.1.2")].dec = nil
	tampon := make([]Flux, 0, 8)
	if r := s.recevoir(ip("192.168.1.2"), paquetTest(), tampon); cap(r) != 8 || len(r) != 0 {
		t.Errorf("tampon perdu : %d/%d", len(r), cap(r))
	}
	s.recevoir(ip("192.168.1.1"), paquetTest(), tampon)
	if e := s.Etat(); e.Paquets["fw"] != 1 {
		t.Errorf("suivant : %+v", e.Paquets)
	}
}
