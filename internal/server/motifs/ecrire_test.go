// SPDX-License-Identifier: GPL-3.0-or-later

package motifs

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"mirador-stack/internal/server/base"
)

// SPEC § 181 (revue du 10/12) : une écriture ratée ne perd plus les
// changements ni les oublis ; ils partent à l'écriture suivante.

func registreTest(t *testing.T) (*Registre, *sql.DB) {
	t.Helper()
	ctx, d := baseTest(t)
	db, err := base.Ouvrir(filepath.Join(d, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := base.Migrer(ctx, db, filepath.Join(d, "copies")); err != nil {
		t.Fatal(err)
	}
	r, err := OuvrirRegistre(ctx, db, nil, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	return r, db
}

func TestRegistreEcritureRateeRemiseEnPlace(t *testing.T) {
	ctx := context.Background()
	r, db := registreTest(t)
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Unix()
	r.Ajouter("Invalid user admin from 203.0.113.5 port 51234", t0)
	r.Ajouter("Started apt-daily.service - Daily apt download activities.", t0)
	if err := r.Ecrire(ctx); err != nil {
		t.Fatal(err)
	}
	// Mises à jour refusées par la base : l'écriture suivante échoue.
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER bloque BEFORE UPDATE ON motifs_logs BEGIN SELECT RAISE(ABORT, 'disque plein simulé'); END`); err != nil {
		t.Fatal(err)
	}
	r.Ajouter("Invalid user git from 192.0.2.1 port 60000", t0+60) // même motif : n = 2
	r.Ajouter("kernel: ata3.00: exception Emask 0x0 SAct 0x1 frozen", t0+60)
	if err := r.Ecrire(ctx); err == nil {
		t.Fatal("écriture attendue en échec")
	}
	// Arrivé entre-temps.
	r.Ajouter("sshd: Connection closed by authenticating user root", t0+120)
	if _, err := db.ExecContext(ctx, `DROP TRIGGER bloque`); err != nil {
		t.Fatal(err)
	}
	if err := r.Ecrire(ctx); err != nil {
		t.Fatal(err)
	}
	var n, total int
	_ = db.QueryRowContext(ctx, `SELECT count(*) FROM motifs_logs`).Scan(&total)
	if total != 4 {
		t.Errorf("%d motifs en base, 4 attendus (changements perdus après l'échec)", total)
	}
	_ = db.QueryRowContext(ctx, `SELECT n FROM motifs_logs WHERE gabarit LIKE 'Invalid user%'`).Scan(&n)
	if n != 2 {
		t.Errorf("compte du motif : %d en base, 2 attendu", n)
	}
}

func TestRegistreOublisRemisEnPlace(t *testing.T) {
	ctx := context.Background()
	r, db := registreTest(t)
	for i := range 100 {
		r.Ajouter(fmt.Sprintf("ancien%d tourne", i), int64(i))
	}
	if err := r.Ecrire(ctx); err != nil {
		t.Fatal(err)
	}
	// Plafond dépassé : les plus anciens sont oubliés (à effacer en base).
	for i := range MaxMotifs {
		r.Ajouter(fmt.Sprintf("app%d démarre", i), int64(1000+i))
	}
	annule, fin := context.WithCancel(ctx)
	fin()
	if err := r.Ecrire(annule); err == nil {
		t.Fatal("écriture attendue en échec")
	}
	if err := r.Ecrire(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = db.QueryRowContext(ctx, `SELECT count(*) FROM motifs_logs`).Scan(&n)
	if n != r.Nombre() {
		t.Errorf("base %d, mémoire %d (oublis perdus après l'échec)", n, r.Nombre())
	}
}
