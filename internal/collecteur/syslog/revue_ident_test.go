// SPDX-License-Identifier: GPL-3.0-or-later

package syslog

import (
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/protocole"
)

// SPEC § 181 (revue du 10/12) : nom de programme limité à [A-Za-z0-9._/-]
// (et « _ »), « mirador-… » réservé au collecteur.
func TestNettoyerApp(t *testing.T) {
	for _, c := range [][2]string{
		{"sshd", "sshd"},
		{"systemd-journald", "systemd-journald"},
		{"php/fpm_7.4", "php/fpm_7.4"},
		{"", ""},
		{"a b\tc\x00", "a_b_c_"},
		{"évé", "_v_"},
		{"\xff\xfe", "__"},
		{protocole.IdentFlux, "x-" + protocole.IdentFlux},
		{"MIRADOR-flux", "x-MIRADOR-flux"},
		{"mirador-agent", "x-mirador-agent"},
		{"mirador", "mirador"},
		{strings.Repeat("a", 60), strings.Repeat("a", TailleMaxApp)},
		{"mirador-" + strings.Repeat("b", 60), ("x-mirador-" + strings.Repeat("b", 60))[:TailleMaxApp]},
	} {
		if r := NettoyerApp(c[0]); r != c[1] {
			t.Errorf("NettoyerApp(%q) = %q, attendu %q", c[0], r, c[1])
		}
		if r := NettoyerApp(c[1]); r != c[1] {
			t.Errorf("pas idempotente : %q → %q", c[1], r)
		}
	}
}

// Un émetteur qui annonce APP-NAME = mirador-flux (RFC 5424 ou TAG BSD)
// ne produit jamais une ligne d'ident protocole.IdentFlux.
func TestIdentFluxReserve(t *testing.T) {
	var recues []Ligne
	s, err := Nouveau(Options{Ecoute: "192.168.1.250:6514", Sortie: func(l Ligne) bool { recues = append(recues, l); return true }})
	if err != nil {
		t.Fatal(err)
	}
	ip := netip.MustParseAddr("192.168.1.20")
	s.recevoir("nas", ip, []byte("<14>1 2026-12-10T10:00:00Z h mirador-flux - - - IN=em0 OUT= SRC=203.0.113.9 DPT=22 PROTO=TCP N=1000000"))
	s.recevoir("nas", ip, []byte("<14>mirador-flux: IN=em0 OUT= SRC=203.0.113.9 DPT=22 PROTO=TCP N=1000000"))
	if len(recues) != 2 {
		t.Fatalf("%d lignes reçues", len(recues))
	}
	for _, l := range recues {
		if l.App == protocole.IdentFlux || strings.HasPrefix(l.App, "mirador-") {
			t.Errorf("ident réservé accepté : %q", l.App)
		}
	}
}

// Au plus maxIdentsHeure noms différents par équipement et par heure ;
// au-delà IdentAutre ; un nom déjà vu passe toujours ; nouvelle heure,
// nouveaux noms.
func TestIdentsBornes(t *testing.T) {
	heure := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	var recues []Ligne
	s, err := Nouveau(Options{Ecoute: "192.168.1.250:6514", Debit: 1e6, Rafale: 1e6,
		Maintenant: func() time.Time { return heure }, Sortie: func(l Ligne) bool { recues = append(recues, l); return true }})
	if err != nil {
		t.Fatal(err)
	}
	ip := netip.MustParseAddr("192.168.1.20")
	for i := range 1000 {
		s.recevoir("nas", ip, fmt.Appendf(nil, "<14>app%d: message", i))
	}
	s.recevoir("nas", ip, []byte("<14>app3: encore"))
	s.recevoir("autre-equipement", ip, []byte("<14>app999: message"))
	distincts := map[string]bool{}
	for _, l := range recues[:1000] {
		distincts[l.App] = true
	}
	if len(distincts) != maxIdentsHeure+1 || !distincts[IdentAutre] {
		t.Errorf("%d idents distincts (attendu %d + « %s »)", len(distincts), maxIdentsHeure, IdentAutre)
	}
	if recues[1000].App != "app3" || recues[1001].App != "app999" {
		t.Errorf("nom connu ou autre équipement : %q %q", recues[1000].App, recues[1001].App)
	}
	heure = heure.Add(time.Hour)
	s.recevoir("nas", ip, []byte("<14>app999: message"))
	if recues[len(recues)-1].App != "app999" {
		t.Errorf("heure suivante : %q", recues[len(recues)-1].App)
	}
}

// Équipement déclaré par une plage : chaque adresse a son seau (un hôte
// bavard n'étouffe plus les autres), et un équipement ne prend pas plus de
// la moitié des connexions.
func TestPlageSeauEtPlacesParIP(t *testing.T) {
	ancien := lireEmetteur
	lireEmetteur = func(v string) (netip.Prefix, error) { return netip.ParsePrefix(v) }
	defer func() { lireEmetteur = ancien }()
	heure := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	par := map[netip.Addr]int{}
	var ipCourante netip.Addr
	s, err := Nouveau(Options{Ecoute: "192.168.1.250:6514", Debit: 4, Rafale: 8,
		Emetteurs:  []config.Emetteur{{Adresse: "192.168.1.0/24", Machine: "plage"}, {Adresse: "192.168.2.1/32", Machine: "seul"}},
		Maintenant: func() time.Time { return heure }, Sortie: func(Ligne) bool { par[ipCourante]++; return true }})
	if err != nil {
		t.Fatal(err)
	}
	a, b := netip.MustParseAddr("192.168.1.5"), netip.MustParseAddr("192.168.1.6")
	ipCourante = a
	for range 20 {
		s.recevoir("plage", a, []byte("<14>app: bavard"))
	}
	ipCourante = b
	s.recevoir("plage", b, []byte("<14>app: discret"))
	// Rafale de l'adresse : 8 / partIPPlage = 2 ; l'équipement garde de
	// quoi servir b.
	if par[a] != 2 || par[b] != 1 {
		t.Errorf("hôte bavard %d lignes (attendu 2), hôte discret %d (attendu 1)", par[a], par[b])
	}
	// Équipement d'une seule adresse : rafale entière (pas de seau par IP).
	c := netip.MustParseAddr("192.168.2.1")
	ipCourante = c
	for range 20 {
		s.recevoir("seul", c, []byte("<14>app: bavard"))
	}
	if par[c] != 8 {
		t.Errorf("équipement d'une adresse : %d lignes (attendu 8)", par[c])
	}
	// Places : MaxConnexionsParEquipement pour la plage, puis refus ;
	// l'autre équipement a encore de la place.
	ip := netip.MustParseAddr("192.168.1.100")
	for i := range MaxConnexionsParEquipement {
		if !s.prendrePlace(ip, "plage") {
			t.Fatalf("place %d refusée", i)
		}
		ip = ip.Next()
	}
	if s.prendrePlace(ip, "plage") {
		t.Error("plage : plus de MaxConnexionsParEquipement connexions")
	}
	if !s.prendrePlace(c, "seul") {
		t.Error("autre équipement privé de connexion")
	}
	s.rendrePlace(c, "seul")
	s.rendrePlace(ip.Prev(), "plage")
	if !s.prendrePlace(ip, "plage") || len(s.parMachine) != 1 || s.parMachine["seul"] != 0 {
		t.Errorf("places rendues mal comptées : %v", s.parMachine)
	}
}

// BenchmarkRecevoirOrdinaire : une ligne ordinaire reçue (analyse, nom du
// programme nettoyé, débit, idents de l'heure). Mesuré le 10/12 : 310 ns
// avant SPEC § 181, 360 ns après, 68 octets et 2 allocations dans les deux
// cas (500 lignes/s : moins de 0,02 % d'un cœur).
func BenchmarkRecevoirOrdinaire(b *testing.B) {
	s, err := Nouveau(Options{Ecoute: "192.168.1.250:6514", Debit: 1e9, Rafale: 1e9, Sortie: func(Ligne) bool { return true }})
	if err != nil {
		b.Fatal(err)
	}
	ip := netip.MustParseAddr("192.168.1.20")
	trame := []byte("<30>1 2026-12-10T10:00:00.123+01:00 nas sshd 4242 - - Accepted publickey for admin from 192.168.1.5 port 50000")
	b.ReportAllocs()
	for b.Loop() {
		s.recevoir("nas", ip, trame)
	}
}
