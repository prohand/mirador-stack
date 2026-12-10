// SPDX-License-Identifier: GPL-3.0-or-later

package auth

import (
	"errors"
	"testing"
)

// Vues retenues par le compte (SPEC § 182) : liste fermée, « si vide » ne
// remplace pas un choix déjà fait.
func TestVuesRetenues(t *testing.T) {
	ctx, u, _ := baseTest(t)
	db := dbTest
	if u.Periode != "" || u.VueAccueil != "" || u.VueConteneurs != "" {
		t.Fatalf("nouveau compte : vues non vides %+v", u)
	}
	if err := DefinirVue(ctx, db, u.ID, VuePeriode, "7d"); err != nil {
		t.Fatal(err)
	}
	if err := DefinirVue(ctx, db, u.ID, VueAccueil, "ruche"); err != nil {
		t.Fatal(err)
	}
	// Reprise d'un ancien choix du navigateur : la période déjà retenue
	// reste, la vue des conteneurs (vide) est reprise.
	if err := DefinirVueSiVide(ctx, db, u.ID, VuePeriode, "1h"); err != nil {
		t.Fatal(err)
	}
	if err := DefinirVueSiVide(ctx, db, u.ID, VueConteneurs, "liste"); err != nil {
		t.Fatal(err)
	}
	lu, err := LireUtilisateurID(ctx, db, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if lu.Periode != "7d" || lu.VueAccueil != "ruche" || lu.VueConteneurs != "liste" {
		t.Errorf("vues lues : %q %q %q", lu.Periode, lu.VueAccueil, lu.VueConteneurs)
	}
	if VueDe(lu, VuePeriode) != "7d" || VueDe(lu, VueAccueil) != "ruche" || VueDe(lu, VueConteneurs) != "liste" || VueDe(lu, "theme") != "" {
		t.Error("VueDe")
	}
	// Refus : valeur ou choix hors liste (rien n'est écrit).
	for _, c := range [][2]string{{VuePeriode, "2h"}, {VuePeriode, "7d'; --"}, {VueAccueil, "carte"}, {"theme", "sombre"}, {"periode = 'x', role", "admin"}} {
		if err := DefinirVue(ctx, db, u.ID, c[0], c[1]); !errors.Is(err, ErrVueInconnue) {
			t.Errorf("%q = %q accepté (%v)", c[0], c[1], err)
		}
	}
	if lu2, _ := LireUtilisateurID(ctx, db, u.ID); lu2.Periode != "7d" || lu2.Role != RoleAdmin {
		t.Error("une valeur refusée a changé le compte")
	}
}
