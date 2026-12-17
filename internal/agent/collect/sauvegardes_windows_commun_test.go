// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"testing"
	"time"

	"mirador-stack/internal/agent/journal"
	"mirador-stack/internal/agent/metrics"
)

// Sauvegardes Windows (SPEC § 236) : dernière exécution d'après les
// événements, résultat d'après le niveau.
func TestEtatSauvegardeWindows(t *testing.T) {
	m := time.Date(2026, 12, 17, 2, 0, 0, 0, time.UTC)
	wsb, veeam := OutilsWindows[0], OutilsWindows[1]
	if r := wsb.requete(); r != "*[System[(EventID=1 or EventID=4 or Level=1 or Level=2)]]" {
		t.Errorf("requête WSB : %s", r)
	}
	// WSB réussie : début 1, fin 4.
	e := wsb.etat([]journal.EvenementCourt{{ID: 4, Niveau: 4, Temps: m.Add(time.Hour)}, {ID: 1, Niveau: 4, Temps: m}})
	if !e.Vu || e.Code != 0 || e.Fin.Sub(e.Debut) != time.Hour {
		t.Errorf("WSB réussie : %+v", e)
	}
	// WSB en échec : un événement d'erreur (numéro quelconque) après le début.
	e = wsb.etat([]journal.EvenementCourt{{ID: 517, Niveau: 2, Temps: m.Add(10 * time.Minute)}, {ID: 1, Niveau: 4, Temps: m}, {ID: 4, Temps: m.Add(-24 * time.Hour)}})
	if e.Code != 1 || !e.Fin.Equal(m.Add(10*time.Minute)) {
		t.Errorf("WSB en échec : %+v", e)
	}
	// Veeam : 190 en avertissement = réussie, en erreur = échec.
	if e = veeam.etat([]journal.EvenementCourt{{ID: 190, Niveau: 3, Temps: m}}); e.Code != 0 || !e.Vu {
		t.Errorf("Veeam avertissement : %+v", e)
	}
	if e = veeam.etat([]journal.EvenementCourt{{ID: 190, Niveau: 2, Temps: m}, {ID: 110, Temps: m.Add(-time.Hour)}}); e.Code != 1 {
		t.Errorf("Veeam échec : %+v", e)
	}
	// Une erreur dans le journal Veeam sans 190 n'est pas une fin.
	if e = veeam.etat([]journal.EvenementCourt{{ID: 300, Niveau: 2, Temps: m}}); e.Vu {
		t.Errorf("Veeam : erreur isolée prise pour une fin : %+v", e)
	}
	// Séries : source « windows ».
	b := metrics.NewBatch(0, nil)
	ajouterSauvegardeWindows(b, "Veeam Agent", etatSauvegarde{Fin: m, Vu: true})
	ajouterSauvegardeWindows(b, "rien", etatSauvegarde{})
	if n := b.Len(); n != 2 { // fin et code
		t.Errorf("%d séries", n)
	}
}
