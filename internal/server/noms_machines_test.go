// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/flotte"
)

// SPEC § 156 : liste donnée au moteur d'alertes. Nom du serveur toujours
// présent ; machine renommée : nouveau nom seulement ; machine supprimée :
// absente.
func TestNomsMachinesPourLesAlertes(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := base.Ouvrir(filepath.Join(dir, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := base.Migrer(ctx, db, dir); err != nil {
		t.Fatal(err)
	}
	m := time.Now()
	for _, nom := range []string{"pc1", "ancien", "jetee"} {
		if _, err := flotte.TokenManuel(ctx, db, nom, "test", m); err != nil {
			t.Fatal(err)
		}
	}
	if err := flotte.Renommer(ctx, db, "ancien", "nouveau", "test", m); err != nil {
		t.Fatal(err)
	}
	if err := flotte.Supprimer(ctx, db, "jetee", "test", m); err != nil {
		t.Fatal(err)
	}
	s := &Serveur{db: db}
	noms, err := s.nomsMachines(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"pc1", "nouveau", InstanceServeur} {
		if !noms[n] {
			t.Errorf("%s absent de la liste : %v", n, noms)
		}
	}
	for _, n := range []string{"ancien", "jetee"} {
		if noms[n] {
			t.Errorf("%s ne doit pas être dans la liste : %v", n, noms)
		}
	}
}
