// SPDX-License-Identifier: GPL-3.0-or-later

package malveillants

import (
	"log/slog"
	"os"
	"strings"
	"testing"
)

// Une ligne démesurée au milieu d'une liste ne fait plus perdre la suite
// (trouvé en écrivant FuzzListe, SPEC § 554).
func TestLigneDemesuree(t *testing.T) {
	b := []byte("203.0.113.1\n" + strings.Repeat("x", 70_000) + "\n203.0.113.2\r\n203.0.113.3")
	if ps := analyser(b, false); len(ps) != 3 {
		t.Errorf("%d adresses lues : %v", len(ps), ps)
	}
}

// FuzzListe : liste abîmée ou piégée. Jamais d'adresse privée ni de plage
// démesurée (un texte faux ne doit pas accuser votre réseau) ; ce qui est
// écrit sur le disque se relit à l'identique.
func FuzzListe(f *testing.F) {
	f.Add([]byte("; Spamhaus\n203.0.113.0/24 ; SBL1\n198.51.100.7\n2001:db8::/32\n10.0.0.0/8\n0.0.0.0/0\n"), false)
	f.Add([]byte("{\"cidr\":\"203.0.113.0/24\"}\n{\"cidr\":7}\n{\"type\":\"metadata\"}\n"), true)
	f.Add([]byte("::ffff:10.0.0.1\n::ffff:0:0/96\nfe80::1%eth0\n192.168.1.1/8\n"), false)
	f.Fuzz(func(t *testing.T, b []byte, enJSON bool) {
		ps := analyser(b, enJSON)
		var s strings.Builder
		for _, p := range ps {
			a := p.Addr()
			if !p.IsValid() || a.IsPrivate() || a.IsLoopback() || a.IsUnspecified() || a.IsLinkLocalUnicast() || a.Is4() && p.Bits() < 8 || a.Is6() && p.Bits() < 19 {
				t.Fatalf("plage acceptée : %v", p)
			}
			s.WriteString(p.String() + "\n")
		}
		if n := len(analyser([]byte(s.String()), false)); n != len(ps) {
			t.Fatalf("%d relues sur %d", n, len(ps))
		}
		src := Source{Cle: "essai", Nom: "Essai"}
		l := &Liste{Dossier: t.TempDir(), Journal: slog.New(slog.DiscardHandler), Sources: []Source{src}}
		if err := os.WriteFile(l.chemin(src), []byte(s.String()), 0o600); err != nil {
			t.Fatal(err)
		}
		l.charger()
		for _, p := range ps[:min(len(ps), 50)] {
			if noms, _ := l.Chercher(p.Addr()); len(noms) != 1 {
				t.Fatalf("%v pas retrouvée", p)
			}
		}
	})
}
