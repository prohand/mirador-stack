// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Alerte instable (SPEC § 224.12) : à la 3e ouverture dans l'heure, le
// message le dit ; ensuite fermetures et réouvertures sont tues ; la fin
// part après 30 min de calme.
func TestAlerteInstable(t *testing.T) {
	b := nouveauBanc(t)
	textes := func(ms []*Message) string {
		var s string
		for _, m := range ms {
			s += Texte(m, Mise{}) + "\n---\n"
		}
		return s
	}
	var id int64
	ouvrir := func() alertes.Alerte {
		id++
		a := alerte(id, "LienCoupe", alertes.Critique, "routeur", b.horloge)
		b.debut(a)
		return a
	}
	// Deux allers-retours normaux : 4 messages.
	for i := 0; i < 2; i++ {
		a := ouvrir()
		if ms := b.avancer(6 * time.Minute); len(ms) != 1 || strings.Contains(textes(ms), "Instable") {
			t.Fatalf("ouverture %d : %d message(s)\n%s", i+1, len(ms), textes(ms))
		}
		b.fin(a)
		if ms := b.avancer(6 * time.Minute); len(ms) != 1 || ms[0].Type != TypeResolution {
			t.Fatalf("fin %d : %d message(s)", i+1, len(ms))
		}
	}
	// 3e ouverture : le message dit « instable ».
	a := ouvrir()
	ms := b.avancer(6 * time.Minute)
	if len(ms) != 1 || !strings.Contains(textes(ms), "Instable : ouverte 3 fois en 1 h") {
		t.Fatalf("3e ouverture :\n%s", textes(ms))
	}
	// Fermetures et réouvertures : plus rien.
	for i := 0; i < 3; i++ {
		b.fin(a)
		if ms := b.avancer(6 * time.Minute); len(ms) != 0 {
			t.Fatalf("fin tue attendue :\n%s", textes(ms))
		}
		a = ouvrir()
		if ms := b.avancer(6 * time.Minute); len(ms) != 0 {
			t.Fatalf("réouverture tue attendue :\n%s", textes(ms))
		}
	}
	// Dernière fin : annoncée après 30 min de calme, une seule fois.
	b.fin(a)
	if ms := b.avancer(20 * time.Minute); len(ms) != 0 {
		t.Fatalf("fin avant le calme :\n%s", textes(ms))
	}
	ms = b.avancer(15 * time.Minute)
	if len(ms) != 1 || ms[0].Type != TypeResolution || !strings.Contains(textes(ms), "Était instable (3 ouvertures en 1 h)") {
		t.Fatalf("fin après le calme :\n%s", textes(ms))
	}
	if ms := b.avancer(time.Hour); len(ms) != 0 {
		t.Fatalf("message en trop :\n%s", textes(ms))
	}
	b.g.mu.Lock()
	reste := len(b.g.debuts)
	b.g.mu.Unlock()
	if reste != 0 {
		t.Errorf("%d alerte(s) gardée(s) en mémoire après l'heure", reste)
	}
	// Une nouvelle ouverture bien plus tard repart de zéro.
	ouvrir()
	if ms := b.avancer(6 * time.Minute); len(ms) != 1 || strings.Contains(textes(ms), "nstable") {
		t.Fatalf("après le calme :\n%s", textes(ms))
	}
}

// Revue du 17/12 (SPEC § 232) : une alerte instable finie attend le calme
// avant d'annoncer sa fin. Une autre alerte du même groupe qui part entre-
// temps ne doit pas l'effacer : sa fin part une fois le calme revenu.
func TestFinInstableGardeeSiAutreAlerteDuGroupePart(t *testing.T) {
	b := nouveauBanc(t)
	var id int64 = 100
	var a alertes.Alerte
	for i := range 3 { // trois débuts en peu de temps : instable
		id++
		a = alerte(id, "LienCoupe", alertes.Critique, "routeur", b.horloge, "iface", "eth0")
		b.debut(a)
		b.avancer(6 * time.Minute)
		if i < 2 {
			b.fin(a)
			b.avancer(6 * time.Minute)
		}
	}
	b.fin(a) // fin retenue : attend le calme
	b.avancer(time.Minute)
	b.debut(alerte(999, "LienCoupe", alertes.Critique, "routeur", b.horloge, "iface", "eth1"))
	b.avancer(6 * time.Minute) // le message d'eth1 part
	n := 0
	for _, m := range b.avancer(40 * time.Minute) {
		for _, r := range m.Resolues {
			if r.ID == a.ID {
				n++
			}
		}
	}
	if n != 1 {
		t.Fatalf("fin de l'alerte instable annoncée %d fois, attendu 1", n)
	}
}
