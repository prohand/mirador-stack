// SPDX-License-Identifier: GPL-3.0-or-later

package cyber

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// n° 64 : base occupée ou en erreur au moment d'écrire : les événements de la
// minute étaient perdus.
func TestEvenementsGardesSiEcritureRatee(t *testing.T) {
	e := ouvrir(t)
	t0 := time.Date(2026, 12, 25, 10, 1, 0, 0, time.UTC)
	x := Evenement{Type: Entree, Machine: "srv1", Adresse: "203.0.113.5", Compte: "root", Detail: RaisonNouvelle, N: 2, Dernier: t0}
	e.Noter(x)
	arrete, annuler := context.WithCancel(context.Background())
	annuler()
	e.Ecrire(arrete, t0) // échoue
	x.N, x.Dernier = 3, t0.Add(time.Minute)
	e.Noter(x) // le même, arrivé depuis
	x.Machine = "srv2"
	e.Noter(x)
	e.Ecrire(context.Background(), t0)
	e.Ecrire(context.Background(), t0) // rien de plus
	l, err := Lister(context.Background(), e.DB, Filtre{Debut: t0.Add(-time.Hour), Fin: t0.Add(time.Hour), Types: []string{Entree}, Max: 10})
	if err != nil {
		t.Fatal(err)
	}
	n := map[string]int64{}
	for _, y := range l {
		n[y.Machine] += int64(y.N)
	}
	if len(l) != 2 || n["srv1"] != 5 || n["srv2"] != 3 {
		t.Errorf("écrits : %+v", l)
	}
	// Base longtemps en panne : la mémoire reste bornée.
	for i := range 5 * maxAttente {
		e.Noter(Evenement{Type: Entree, Machine: fmt.Sprint("m", i), Dernier: t0})
		if i%maxAttente == 0 {
			e.Ecrire(arrete, t0)
		}
	}
	e.Ecrire(arrete, t0)
	if len(e.attente) > 2*maxAttente {
		t.Errorf("%d événements en mémoire", len(e.attente))
	}
}
