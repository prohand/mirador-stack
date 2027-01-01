// SPDX-License-Identifier: GPL-3.0-or-later

package changements

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"mirador-stack/internal/server/base"
)

// « C'est moi » (SPEC § 606) : seul le changement vu est reconnu, pas le même
// ailleurs, ni le même arrivé après l'affichage de la page.
func TestReconnaitre(t *testing.T) {
	ctx := context.Background()
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := base.Migrer(ctx, db, filepath.Join(t.TempDir(), "copies")); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now().Truncate(time.Second)
	noter := func(machine, typ, detail string, le time.Time) {
		if _, err := db.Exec(`INSERT INTO changements(machine, le, type, detail) VALUES (?, ?, ?, ?)`, machine, le.Unix(), typ, detail); err != nil {
			t.Fatal(err)
		}
	}
	const mdp = "Mot de passe changé : lea"
	noter("web1", Compte, mdp, t0.Add(-25*time.Hour)) // trop vieux pour alerter
	noter("web1", Compte, mdp, t0.Add(-5*time.Hour))
	noter("web1", Compte, mdp, t0.Add(-4*time.Hour))
	noter("web2", Compte, mdp, t0.Add(-3*time.Hour))
	noter("web1", Port, "Port ouvert : 22", t0) // jamais une alerte de ce genre

	k1, k2 := Cle{"web1", Compte, mdp}, Cle{"web2", Compte, mdp}
	d, err := DerniersAAlerter(ctx, db, t0)
	if err != nil || len(d) != 2 || !d[k1].Equal(t0.Add(-4*time.Hour)) || !d[k2].Equal(t0.Add(-3*time.Hour)) {
		t.Fatalf("derniers : %v %v", d, err)
	}
	vu, err := DernierID(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	reconnaitre := func(vu int64) {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := Reconnaitre(ctx, tx, k1, vu, "web:admin"); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	nb := func() int {
		l, err := AAlerter(ctx, db, Compte, t0, 100)
		if err != nil {
			t.Fatal(err)
		}
		return len(l)
	}
	noter("web1", Compte, mdp, t0.Add(-time.Minute)) // après l'affichage
	if nb() != 4 {
		t.Fatalf("avant : %d", nb())
	}
	reconnaitre(vu)
	if nb() != 2 {
		t.Fatalf("le changement pas encore vu doit alerter, comme celui de web2 : %d", nb())
	}
	if d, _ := DerniersAAlerter(ctx, db, t0); !d[k1].Equal(t0.Add(-time.Minute)) {
		t.Errorf("dernier de web1 : %v", d[k1])
	}
	reconnaitre(vu + 1)
	if d, _ := DerniersAAlerter(ctx, db, t0); nb() != 1 || len(d) != 1 {
		t.Errorf("reste : %d, %v", nb(), d)
	}
	// L'historique garde tout.
	if l, err := ListerType(ctx, db, Compte, t0.Add(-48*time.Hour), 100); err != nil || len(l) != 5 {
		t.Errorf("historique : %d %v", len(l), err)
	}
}
