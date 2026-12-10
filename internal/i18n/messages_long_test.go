// SPDX-License-Identifier: GPL-3.0-or-later

package i18n

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
)

// Textes longs (SPEC § 181 (revue du 10/12)) : le retour en arrière des
// modèles coûtait environ n⁴ (296 ms pour 2,9 Ko). Les échecs déjà vus sont
// maintenant retenus : même résultat, en temps raisonnable.

// suiteReference : l'ancienne recherche, sans mémoire (sert de référence).
func suiteReference(m modele, s string, i int, vals []string) bool {
	if i == len(m.types) {
		return s == ""
	}
	apres := m.morceaux[i+1]
	for fin := 1; fin <= len(s); fin++ {
		v := s[:fin]
		if !valeurPermise(m.types[i], v) {
			if m.types[i] != 's' {
				return false
			}
			continue
		}
		if !strings.HasPrefix(s[fin:], apres) {
			continue
		}
		if suiteReference(m, s[fin+len(apres):], i+1, vals) {
			vals[i] = v
			return true
		}
	}
	return false
}

func valeursReference(m modele, s string) ([]string, bool) {
	if !strings.HasPrefix(s, m.morceaux[0]) || !strings.HasSuffix(s, m.morceaux[len(m.morceaux)-1]) {
		return nil, false
	}
	vals := make([]string, len(m.types))
	if suiteReference(m, s[len(m.morceaux[0]):], 0, vals) {
		return vals, true
	}
	return nil, false
}

var modelesEssai = []string{
	"Prévu : %s (%s × %s = %s, limité par le plafond : ~%d j gardés)",
	"Coupure de %s (%s → %s), %d machine(s) revenue(s) : ",
	"%s : %d adresse(s) gardée(s) sur %s",
	"%s a répondu en %.1f s",
	"sauvegarde : %s",
	"%s%s : %s",
}

// texteAdverse : les morceaux du modèle répétés jusqu'à la taille voulue,
// puis la fin du modèle : beaucoup de découpages possibles, aucun bon.
func texteAdverse(m modele, taille int) string {
	var b strings.Builder
	b.WriteString(m.morceaux[0])
	rempl := strings.Repeat(strings.Join(m.morceaux[1:], "x"), 3) + " "
	for b.Len() < taille {
		b.WriteString(rempl)
	}
	b.WriteString(m.morceaux[len(m.morceaux)-1])
	return b.String()
}

func TestValeursIdentiquesAvantApres(t *testing.T) {
	alea := rand.New(rand.NewPCG(1, 2))
	valeurs := []string{"web1", "12", "-3", "0,5", "a : b", " (x)", "", "×", "1.5", " = ", ", limité"}
	for _, fr := range modelesEssai {
		m, _ := compiler(fr, fr)
		var textes []string
		// Textes construits sur le modèle, avec des valeurs piégées.
		for range 300 {
			var b strings.Builder
			b.WriteString(m.morceaux[0])
			for i := range m.types {
				for range 1 + alea.IntN(3) {
					b.WriteString(valeurs[alea.IntN(len(valeurs))])
				}
				if alea.IntN(4) == 0 {
					b.WriteString(m.morceaux[1+alea.IntN(len(m.morceaux)-1)])
				}
				b.WriteString(m.morceaux[i+1])
			}
			textes = append(textes, b.String())
		}
		textes = append(textes, texteAdverse(m, 100), texteAdverse(m, 250))
		for _, s := range textes {
			v1, ok1 := m.valeurs(s)
			v2, ok2 := valeursReference(m, s)
			if ok1 != ok2 || !slices.Equal(v1, v2) {
				t.Fatalf("%q sur %q : %v %q, attendu %v %q", fr, s, ok1, v1, ok2, v2)
			}
		}
	}
}

func TestValeursTexteLong(t *testing.T) {
	m, _ := compiler(modelesEssai[0], modelesEssai[0])
	s := texteAdverse(m, 2900)
	t0 := time.Now()
	for range 5 {
		m.valeurs(s)
	}
	// Avant : environ 125 ms par essai sur cette machine (n⁴) ; après :
	// quelques dizaines de µs. Large marge pour -race et les machines lentes.
	if d := time.Since(t0) / 5; d > 20*time.Millisecond {
		t.Errorf("texte de %d octets : %v par essai (trop lent)", len(s), d)
	}
}

// BenchmarkMessageLong : texte de 2,9 Ko qui ressemble à un modèle.
func BenchmarkMessageLong(b *testing.B) {
	m, _ := compiler(modelesEssai[0], modelesEssai[0])
	s := texteAdverse(m, 2900)
	for b.Loop() {
		m.valeurs(s)
	}
}
