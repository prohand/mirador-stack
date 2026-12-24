// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// Places de lecture (SPEC § 317) : 2 par compte, 3 en tout.
func TestPlacesLecteur(t *testing.T) {
	l := NouveauLecteur(nil, nil)
	court := func(id int64) context.Context {
		ctx, fin := context.WithTimeout(PourCompte(context.Background(), id), 50*time.Millisecond)
		t.Cleanup(fin)
		return ctx
	}
	r1, err1 := l.prendre(court(1))
	_, err2 := l.prendre(court(1))
	if err := errors.Join(err1, err2); err != nil {
		t.Fatal(err)
	}
	if _, err := l.prendre(court(1)); err == nil {
		t.Error("3e lecture du même compte acceptée")
	}
	r3, err := l.prendre(court(2))
	if err != nil {
		t.Fatalf("autre compte : %v", err)
	}
	r3()
	r1()
	if _, err := l.prendre(court(1)); err != nil {
		t.Errorf("place rendue : %v", err)
	}
}

func TestParMachine(t *testing.T) {
	var ech []Echantillon
	for i := range 10 {
		ech = append(ech, Echantillon{Etiquettes: labels.FromStrings("instance", "a"), Valeur: float64(i)})
	}
	ech = append(ech, Echantillon{Etiquettes: labels.FromStrings("instance", "b")})
	if g := ParMachine(ech, 3); len(g) != 4 || g[3].Etiquettes.Get("instance") != "b" {
		t.Errorf("%v", g)
	}
}
