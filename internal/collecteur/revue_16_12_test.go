// SPDX-License-Identifier: GPL-3.0-or-later

package collecteur

import (
	"testing"
	"time"

	essais "mirador-stack/internal/sondes"
)

// Revue du 16/12, SPEC § 230 : chaque motif nouveau ou changé compte pour
// un changement. Avant, trois motifs changés dans la même configuration
// passaient ensemble à la fin du délai (trois questions en une heure).
func TestContenuUnChangementParHeure(t *testing.T) {
	t0 := time.Unix(1_800_000_000, 0)
	sonde := func(nom, motif string) essais.Sonde {
		return essais.Sonde{Nom: nom, Type: essais.HTTP, Cible: "http://192.0.2.10/" + nom, Contenu: motif}
	}
	a, b := sonde("a", "x"), sonde("b", "y")
	etat := etatContenu{Le: t0.Unix(), Valeurs: map[string]motifSonde{cleContenu(a): motifDe(a), cleContenu(b): motifDe(b)}}
	recues := []essais.Sonde{sonde("a", "x2"), sonde("b", "y2"), sonde("c", "z")}

	// Deux heures après le dernier changement : un seul passe (a).
	h := t0.Add(2 * time.Hour)
	eff, actifs, nouvel, revoir := filtrerContenu(recues, etat, h)
	if eff[0].Contenu != "x2" || eff[1].Contenu != "y" || actifs[2] || nouvel.Le != h.Unix() || !revoir.Equal(h.Add(time.Hour)) {
		t.Fatalf("1re heure : %q %q actif c=%v le=%d revoir=%v", eff[0].Contenu, eff[1].Contenu, actifs[2], nouvel.Le, revoir)
	}
	// Une demi-heure plus tard : rien de plus.
	eff, actifs, _, _ = filtrerContenu(recues, nouvel, h.Add(30*time.Minute))
	if eff[1].Contenu != "y" || actifs[2] {
		t.Fatalf("changement accepté avant l'heure : %q %v", eff[1].Contenu, actifs[2])
	}
	// Heure suivante : b ; puis c.
	h = h.Add(time.Hour)
	eff, actifs, nouvel, revoir = filtrerContenu(recues, nouvel, h)
	if eff[1].Contenu != "y2" || actifs[2] || revoir.IsZero() {
		t.Fatalf("2e heure : %q %v %v", eff[1].Contenu, actifs[2], revoir)
	}
	h = h.Add(time.Hour)
	_, actifs, nouvel, revoir = filtrerContenu(recues, nouvel, h)
	if !actifs[2] || !revoir.IsZero() || len(nouvel.Valeurs) != 3 {
		t.Fatalf("3e heure : %v %v %v", actifs[2], revoir, nouvel.Valeurs)
	}
	// Première fois sur ce collecteur (rien d'accepté avant) : tout passe.
	_, actifs, nouvel, revoir = filtrerContenu(recues, etatContenu{}, t0)
	if !actifs[0] || !actifs[1] || !actifs[2] || !revoir.IsZero() || nouvel.Le != t0.Unix() {
		t.Fatalf("installation : %v %v %d", actifs, revoir, nouvel.Le)
	}
	// Même sonde en double avec un autre motif : pas de question en plus,
	// l'état garde le motif accepté.
	double := []essais.Sonde{sonde("a", "x"), sonde("a", "autre")}
	eff, _, nouvel, _ = filtrerContenu(double, etat, t0.Add(10*time.Minute))
	if eff[1].Contenu != "x" || nouvel.Valeurs[cleContenu(a)].Contenu != "x" {
		t.Fatalf("double : %q %v", eff[1].Contenu, nouvel.Valeurs)
	}
}
