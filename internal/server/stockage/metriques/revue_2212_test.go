// SPDX-License-Identifier: GPL-3.0-or-later

package metriques

import (
	"fmt"
	"testing"
	"time"

	"mirador-stack/internal/server/stockage"
)

// lotTampon : séries aux étiquettes de longueurs différentes, pour qu'un
// tampon réutilisé à tort se voie dans les noms.
func lotTampon(tour int) []stockage.Serie {
	var out []stockage.Serie
	for i := range 40 {
		s := serie("node_load1", fmt.Sprintf("machine-%0*d", 2+i%7, i), pt(time.Duration(tour)*15*time.Second, float64(i)))
		if i%3 == 0 { // étiquette vide : ignorée par la base, comme avant
			s.Labels = append(s.Labels, stockage.Label{Nom: "vide", Valeur: ""})
		}
		out = append(out, s)
	}
	return out
}

// Écriture sans recopier les étiquettes des séries connues (SPEC § 285) :
// chaque série garde son nom, ses points et pas de doublon, avant et après
// un redémarrage.
func TestEcrireEtiquettesReutilisees(t *testing.T) {
	dir := t.TempDir()
	h := nouvelleHorloge(t0.Add(time.Minute))
	m := ouvrir(t, dir, h)
	verifier := func(points int) {
		t.Helper()
		ss, err := m.Lire(ctx, t0.Add(-time.Minute).UnixMilli(), t0.Add(5*time.Minute).UnixMilli(), toutLir, nom("node_load1"))
		if err != nil {
			t.Fatal(err)
		}
		vues := map[string]stockage.Serie{}
		for _, s := range ss {
			vues[s.Valeur("instance")] = s
		}
		if len(ss) != 40 || len(vues) != 40 {
			t.Fatalf("%d séries, %d noms (40 attendus)", len(ss), len(vues))
		}
		for i := range 40 {
			s := vues[fmt.Sprintf("machine-%0*d", 2+i%7, i)]
			if len(s.Points) != points || s.Points[points-1].V != float64(i) {
				t.Fatalf("série %d : %+v", i, s)
			}
		}
	}
	for tour := range 3 {
		if err := m.Ecrire(ctx, lotTampon(tour)); err != nil {
			t.Fatal(err)
		}
	}
	verifier(3)
	if err := m.Fermer(); err != nil {
		t.Fatal(err)
	}
	m = ouvrir(t, dir, h)
	defer m.Fermer()
	if err := m.Ecrire(ctx, lotTampon(3)); err != nil {
		t.Fatal(err)
	}
	verifier(4)
}

func BenchmarkEcrire(b *testing.B) {
	h := nouvelleHorloge(t0)
	m, err := Ouvrir(Options{Dossier: b.TempDir(), Maintenant: h.maintenant})
	if err != nil {
		b.Fatal(err)
	}
	defer m.Fermer()
	var lot []stockage.Serie
	for i := range 600 { // lot typique d'un agent
		lot = append(lot, serie("node_systemd_unit_state", fmt.Sprintf("service-%d.service", i), stockage.Point{}))
	}
	n := 0
	b.ReportAllocs()
	for b.Loop() {
		for i := range lot {
			lot[i].Points[0] = pt(time.Duration(n)*time.Second, float64(n*i%977))
		}
		n++
		if err := m.Ecrire(ctx, lot); err != nil {
			b.Fatal(err)
		}
	}
}
