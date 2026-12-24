// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/base"
)

// « utilisateur-secours » retire aussi la connexion unique (SPEC § 310).
func TestUtilisateurSecoursOIDC(t *testing.T) {
	ctx, now := context.Background(), time.Now()
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := base.Migrer(ctx, db, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if err := auth.CreerUtilisateur(ctx, db, "admin", auth.RoleAdmin, "mot-de-passe-essai-1", "test", "", now); err != nil {
		t.Fatal(err)
	}
	if err := auth.LierOIDC(ctx, db, "admin", "idp|1", "", now); err != nil {
		t.Fatal(err)
	}
	avant, _ := auth.LireUtilisateur(ctx, db, "admin")
	for i, annonce := range []bool{true, false} { // la seconde fois : plus de lien
		var so bytes.Buffer
		if _, err := commandeConsole(ctx, db, "utilisateur-secours", []string{"admin"}, &so, now); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(so.String(), "connexion unique retiré") != annonce {
			t.Errorf("passage %d : %s", i, so.String())
		}
	}
	u, _ := auth.LireUtilisateur(ctx, db, "admin")
	if u.SujetOIDC != "" || u.Generation <= avant.Generation {
		t.Errorf("compte : %+v", u)
	}
	if n, _ := auth.IdentiteRetiree(ctx, db, "idp|1"); !n {
		t.Error("identité non retenue")
	}
	if err := auth.LierOIDC(ctx, db, "admin", "idp|1", "", now); err == nil {
		t.Error("identité retirée liée d'office")
	}
}
