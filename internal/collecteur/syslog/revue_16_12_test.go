// SPDX-License-Identifier: GPL-3.0-or-later

package syslog

import (
	"bufio"
	"net/netip"
	"strings"
	"testing"
	"time"
)

// Revue du 16/12, SPEC § 230.3 : lignes vides et lignes refusées (format)
// prennent un jeton du débit de l'émetteur, comme un message. Avant, elles
// étaient gratuites : un flot de lignes vides ou illisibles échappait à la
// limite.
func TestLignesVidesEtRefuseesComptees(t *testing.T) {
	heure := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	recues := 0
	nouveau := func() *Serveur {
		s, err := Nouveau(Options{Ecoute: "192.168.1.250:6514", Debit: 0.001, Rafale: 3,
			Maintenant: func() time.Time { return heure }, Sortie: func(Ligne) bool { recues++; return true }})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	ip := netip.MustParseAddr("192.168.1.20")
	// Lignes illisibles : la rafale (3) y passe, la ligne valide est refusée.
	s := nouveau()
	for range 3 {
		s.recevoir("nas", ip, []byte("pas un message syslog"))
	}
	s.recevoir("nas", ip, []byte("<14>app: valide"))
	if recues != 0 || s.refus[RefusFormat].Load() != 3 || s.refus[RefusDebit].Load() != 1 {
		t.Errorf("lignes refusées : %d reçue(s), format %d, débit %d (attendu 0, 3, 1)",
			recues, s.refus[RefusFormat].Load(), s.refus[RefusDebit].Load())
	}
	// Au-delà du débit, une ligne illisible est comptée en « debit ».
	s.recevoir("nas", ip, []byte("illisible"))
	if s.refus[RefusDebit].Load() != 2 || s.refus[RefusFormat].Load() != 3 {
		t.Errorf("illisible hors débit : format %d, débit %d", s.refus[RefusFormat].Load(), s.refus[RefusDebit].Load())
	}
	// Lignes vides : idem.
	s = nouveau()
	s.compterVides("nas", ip, 3)
	s.recevoir("nas", ip, []byte("<14>app: valide"))
	if recues != 0 {
		t.Errorf("après 3 lignes vides : %d ligne(s) reçue(s), attendu 0", recues)
	}
}

// Lecture : lignes vides comptées ; la fin de ligne collée à une trame
// RFC 5425 ne compte pas ; un long flot de lignes vides rend la main.
func TestLireTrameVides(t *testing.T) {
	r := bufio.NewReader(strings.NewReader("\n\r\n\n<14>app: un\n5 <14>a\n5 <14>b\r\n<14>c\n" + strings.Repeat("\n", 100)))
	attendu := []struct {
		msg   string
		vides int
	}{{"<14>app: un", 3}, {"<14>a", 0}, {"<14>b", 0}, {"<14>c", 0}, {"", maxVidesSuite}, {"", 100 - maxVidesSuite}}
	for i, a := range attendu {
		b, vides, err := lireTrameVides(r, nil)
		if i < len(attendu)-1 && err != nil {
			t.Fatalf("%d : %v", i, err)
		}
		if string(b) != a.msg || vides != a.vides {
			t.Errorf("%d : %q, %d vide(s) (attendu %q, %d)", i, b, vides, a.msg, a.vides)
		}
	}
}
