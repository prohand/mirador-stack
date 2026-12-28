// SPDX-License-Identifier: GPL-3.0-or-later

package attaques

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// Le fil, les compteurs d'une heure, et ce qui n'est pas une attaque.
func TestDirect(t *testing.T) {
	h := time.Date(2026, 12, 28, 22, 14, 30, 0, time.UTC)
	d := Nouveau(func() time.Time { return h })
	_, signal := d.Depuis(0, 10)
	d.Noter(Evenement{Le: h, Genre: SSH, IP: "::ffff:203.0.113.18", Lieu: "vps-web"})
	select {
	case <-signal:
	default:
		t.Error("l'arrivée d'un essai doit réveiller les pages")
	}
	d.Noter(Evenement{Le: h.Add(-30 * time.Minute), Genre: SSH, IP: "203.0.113.19", N: 4})
	for _, e := range []Evenement{
		{Le: h, Genre: SSH, IP: "192.168.1.4"},                            // locale
		{Le: h, Genre: SSH, IP: "pas une adresse"},                        //
		{Le: h, Genre: "inconnu", IP: "203.0.113.18"},                     //
		{Le: h.Add(-2 * time.Hour), Genre: Messagerie, IP: "203.0.113.1"}, // historique relu
	} {
		d.Noter(e)
	}
	l, _ := d.Depuis(0, 10)
	if len(l) != 2 || l[0].IP != "203.0.113.18" || l[0].N != 1 || l[1].N != 4 {
		t.Fatalf("fil : %+v", l)
	}
	if l, _ := d.Depuis(l[0].ID, 10); len(l) != 1 || l[0].IP != "203.0.113.19" {
		t.Errorf("suite du fil : %+v", l)
	}
	if m := d.ParMinute(SSH); m[59] != 1 || m[29] != 4 {
		t.Errorf("par minute : %v", m)
	}
	h = h.Add(31 * time.Minute) // l'essai le plus ancien sort de l'heure
	if m := d.ParMinute(SSH); m[28] != 1 || somme(m) != 1 {
		t.Errorf("une heure plus tard : %v", m)
	}
}

func somme(m [60]int) (n int) {
	for _, x := range m {
		n += x
	}
	return n
}

// Une alerte de CrowdSec est relue à chaque tour : comptée une fois.
func TestDirectAlerteRelue(t *testing.T) {
	h := time.Now()
	d := Nouveau(nil)
	for range 3 {
		d.Noter(Evenement{Le: h, Genre: CrowdSec, IP: "203.0.113.18", Cle: 7})
	}
	d.Noter(Evenement{Le: h, Genre: CrowdSec, IP: "203.0.113.18", Cle: 8})
	if l, _ := d.Depuis(0, 10); len(l) != 2 || somme(d.ParMinute(CrowdSec)) != 2 {
		t.Errorf("%+v", l)
	}
}

// Mémoire bornée, quelle que soit la rafale ; textes coupés proprement.
func TestDirectBornes(t *testing.T) {
	d := Nouveau(nil)
	for range 5000 {
		d.Noter(Evenement{Le: time.Now(), Genre: Web, IP: "203.0.113.18", Detail: strings.Repeat("é", 200)})
	}
	l, _ := d.Depuis(0, 1000)
	if len(l) != maxRecents || cap(d.recents) > 2*maxRecents {
		t.Errorf("%d gardés, place pour %d", len(l), cap(d.recents))
	}
	if x := l[0].Detail; len(x) > maxTexte+3 || !utf8.ValidString(x) {
		t.Errorf("détail : %q", x)
	}
	var rien *Direct
	rien.Noter(Evenement{Genre: SSH, IP: "203.0.113.18"}) // sans suivi : rien, pas de panne
	if l, s := rien.Depuis(0, 1); l != nil || s != nil || rien.ParMinute(SSH) != [60]int{} || !rien.Debut().IsZero() {
		t.Error("suivi absent")
	}
}

func BenchmarkNoter(b *testing.B) {
	d := Nouveau(nil)
	e := Evenement{Le: time.Now(), Genre: SSH, IP: "203.0.113.18", Lieu: "vps-web"}
	b.ReportAllocs()
	for b.Loop() {
		e.Le = time.Now()
		d.Noter(e)
	}
}
