// SPDX-License-Identifier: GPL-3.0-or-later

package ipam

import (
	"context"
	"testing"
)

// Page « Toutes les adresses » : chargement puis exposition et
// sous-réseau de chaque adresse (revue du 16/12, SPEC § 230.4 : sous-réseau
// de chaque adresse calculé une fois dans Charger).
func BenchmarkExpositionToutes(b *testing.B) {
	s, reg, t0 := preparer(b)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		d, err := Charger(context.Background(), s.DB, reg, t0)
		if err != nil {
			b.Fatal(err)
		}
		for _, a := range d.Toutes() {
			_ = d.Exposition(a.IP)
			_, _ = d.ReseauDe(a.IP)
		}
		_, _ = d.HorsReseau(), d.Publiques()
	}
}

// Seulement l'exposition et le sous-réseau des 2 200 adresses (données
// déjà chargées).
func BenchmarkExpositionSeule(b *testing.B) {
	s, reg, t0 := preparer(b)
	d, err := Charger(context.Background(), s.DB, reg, t0)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for _, a := range d.Toutes() {
			_ = d.Exposition(a.IP)
			_, _ = d.ReseauDe(a.IP)
		}
		_, _ = d.HorsReseau(), d.Publiques()
	}
}
