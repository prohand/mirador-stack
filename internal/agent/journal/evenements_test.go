// SPDX-License-Identifier: GPL-3.0-or-later

package journal

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPrioriteWindows(t *testing.T) {
	attendu := map[uint8]string{0: "info", 1: "crit", 2: "err", 3: "warning", 4: "info", 5: "debug", 9: "info"}
	for niveau, nom := range attendu {
		e := Entree{Priorite: prioriteWindows(niveau)}
		if e.Niveau() != nom {
			t.Errorf("niveau %d : %s, attendu %s", niveau, e.Niveau(), nom)
		}
	}
}

func TestRequeteDepuis(t *testing.T) {
	q := requeteDepuis(1234, 43200000)
	for _, morceau := range []string{"EventRecordID>1234", "timediff(@SystemTime)<=43200000", "Level=4"} {
		if !strings.Contains(q, morceau) {
			t.Errorf("%q absent de %q", morceau, q)
		}
	}
	if strings.Contains(q, "Level=5") {
		t.Error("niveau détaillé demandé")
	}
}

func TestCurseurEvenements(t *testing.T) {
	c := curseurEvenements{"Application": 45, "System": 123}
	if c.String() != "System=123;Application=45" {
		t.Fatalf("%q", c.String())
	}
	if !curseurValide(c.String()) {
		t.Fatal("curseur refusé")
	}
	lu := lireCurseurEvenements("System=123;Application=45")
	if lu["System"] != 123 || lu["Application"] != 45 || len(lu) != 2 {
		t.Errorf("%v", lu)
	}
	// Morceaux inconnus ou illisibles ignorés ; curseur journald : rien.
	lu = lireCurseurEvenements("System=abc;Security=9;Application=7;x")
	if len(lu) != 1 || lu["Application"] != 7 {
		t.Errorf("%v", lu)
	}
	if lu := lireCurseurEvenements("s=0a1b;i=2;b=3"); len(lu) != 0 {
		t.Errorf("curseur journald lu : %v", lu)
	}
	if lu := lireCurseurEvenements("System=1\nApplication=2"); len(lu) != 0 {
		t.Errorf("curseur invalide lu : %v", lu)
	}
}

func TestMessageEvenement(t *testing.T) {
	if m := messageEvenement(7036, "Le service a démarré.\r\nSuite\r\n  "); m != "[7036] Le service a démarré.\nSuite" {
		t.Errorf("%q", m)
	}
	if m := messageEvenement(1000, ""); !strings.HasPrefix(m, "[1000] (pas de texte") {
		t.Errorf("%q", m)
	}
	long := messageEvenement(1, strings.Repeat("é", tailleMaxMessage))
	if len(long) > tailleMaxMessage || !utf8.ValidString(long) {
		t.Errorf("message long : %d octets, valide %v", len(long), utf8.ValidString(long))
	}
}
