// SPDX-License-Identifier: GPL-3.0-or-later

package logs

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// Le résultat du masquage reste borné, quelles que soient les expressions
// (SPEC § 305) ; un modèle répété ne compte qu'une fois.
func TestMasquageBorne(t *testing.T) {
	perso := make([]string, MaxPerso)
	for i := range perso {
		perso[i] = "x*"
	}
	m, err := NewMasqueur(nil, perso)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{strings.Repeat("a", tailleMaxLigneMasquee), strings.Repeat("é", tailleMaxLigneMasquee)} {
		if got := m.Masquer(s); len(got) > 2*tailleMaxLigneMasquee || !utf8.ValidString(got) {
			t.Errorf("%d octets, UTF-8 valable : %v", len(got), utf8.ValidString(got))
		}
	}
	// Ligne ordinaire : pas coupée.
	m, _ = NewMasqueur(nil, []string{"secret"})
	if got := m.Masquer(strings.Repeat("b", 16_000) + " secret"); got != strings.Repeat("b", 16_000)+" ***" {
		t.Errorf("ligne changée : %d octets", len(got))
	}
	un := ModelesDisponibles()[0]
	seul, _ := NewMasqueur([]string{un}, nil)
	repete, err := NewMasqueur(strings.Split(strings.Repeat(un+",", 5000)+un, ","), nil)
	if err != nil || len(repete.regles) != len(seul.regles) {
		t.Errorf("modèle répété : %d règles, attendu %d (%v)", len(repete.regles), len(seul.regles), err)
	}
	if _, err := NewMasqueur([]string{strings.Repeat("z", 1<<20)}, nil); err == nil || len(err.Error()) > 1000 {
		t.Error("nom inconnu : refus attendu, message court")
	}
}
