// SPDX-License-Identifier: GPL-3.0-or-later

package texte

import (
	"strings"
	"testing"
)

func TestLigneEtTerminal(t *testing.T) {
	if g := Ligne("a\nb\x1b[2J\u2028c\u202ed", 0); g != "a b [2J c d" {
		t.Errorf("%q", g)
	}
	if g := Ligne("éééé", 3); g != "éé…" {
		t.Errorf("%q", g)
	}
	var b strings.Builder
	if err := CopierTerminal(&b, strings.NewReader("é\t1\n\x1b]52;c;x\x07\u009b2J\n")); err != nil || b.String() != "é\t1\n·]52;c;x··2J\n" {
		t.Errorf("%q %v", b.String(), err)
	}
	for s, veut := range map[string]bool{"école µ°": false, "a\x1b": true, "a\u0085": true, "": false} {
		if Controles(s) != veut {
			t.Errorf("Controles(%q)", s)
		}
	}
}

func TestCellule(t *testing.T) {
	for s, veut := range map[string]string{
		"=1+1": "'=1+1", "vmbr0": "vmbr0", "a-b": "a-b", "x;=1": "x;'=1", "x; \"@a": "x; \"'@a", "'=1": "'=1", "": "",
		"pve-1 / disque": "pve-1 / disque", "\t=1": "'\t=1",
	} {
		if g := Cellule(s); g != veut {
			t.Errorf("%q : %q, attendu %q", s, g, veut)
		}
	}
}

func TestVerifierYAML(t *testing.T) {
	if err := VerifierYAML([]byte("a: &x texte\nb: 2\n"), 100); err != nil {
		t.Error(err)
	}
	for _, s := range []string{"a: &x texte\nb: *x\n", "a: " + strings.Repeat("z", 200), "a: [", "b: &m {c: 1}\nd:\n  <<: *m\n"} {
		if VerifierYAML([]byte(s), 100) == nil {
			t.Errorf("accepté : %.20s", s)
		}
	}
}
