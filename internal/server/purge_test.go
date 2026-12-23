// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/base"
	srvconfig "mirador-stack/internal/server/config"
)

// Relecture du 21/11 : les vieilles lignes partent, les récentes, les
// maintenances récurrentes et la dernière sauvegarde réussie restent.
func TestPurgerTables(t *testing.T) {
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
	m := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	vieux, recent := m.Add(-200*24*time.Hour).Unix(), m.Add(-time.Hour).Unix()
	// Silences et maintenances : en millisecondes, comme notif.ms (revue du 27/11).
	vieuxMs, recentMs := m.Add(-200*24*time.Hour).UnixMilli(), m.Add(-time.Hour).UnixMilli()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO machines(id, nom, statut, cree_le) VALUES (1, 'pc1', 'approuvee', 1)`, nil},
		{`INSERT INTO silences(selecteur, debut, fin, auteur, cree_le) VALUES ('a', ?, ?, 'x', 1), ('b', ?, ?, 'x', 1)`, []any{vieuxMs, vieuxMs, recentMs, m.UnixMilli() + 3600_000}},
		{`INSERT INTO maintenances(cible, debut, fin, recurrence, auteur, cree_le) VALUES ('machine:pc1', ?, ?, '', 'x', 1), ('machine:pc1', 0, 0, '{"jours":[1]}', 'x', 1)`, []any{vieuxMs, vieuxMs}},
		{`INSERT INTO tokens(machine_id, empreinte, cree_le, revoque_le) VALUES (1, x'01', 1, ?), (1, x'02', 1, 0)`, []any{vieux}},
		{`INSERT INTO notes_incidents(incident, le, qui, texte) VALUES (1, ?, 'x', 'vieux'), (2, ?, 'x', 'récent')`, []any{vieux, recent}},
		{`INSERT INTO sauvegardes(demandee_le, fin, statut, origine) VALUES (1, ?, 'ok', 'planifiee'), (2, ?, 'echec', 'planifiee')`, []any{vieux - 10, vieux}},
		{`INSERT INTO noms_anciens(machine_id, nom, jusqu_a) VALUES (1, 'ancien-pc1', ?)`, []any{vieux}},
	} {
		if _, err := db.Exec(q.sql, q.args...); err != nil {
			t.Fatal(q.sql, err)
		}
	}
	n, err := purgerTables(ctx, db, m, 180*24*time.Hour, 30*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	compte := func(table string) int {
		var c int
		_ = db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&c) // #nosec G202 -- nom de table fixe du test
		return c
	}
	if n != 6 || compte("silences") != 1 || compte("maintenances") != 1 || compte("tokens") != 1 ||
		compte("notes_incidents") != 1 || compte("sauvegardes") != 1 || compte("noms_anciens") != 0 {
		t.Errorf("%d lignes retirées ; restent : silences %d, maintenances %d, tokens %d, notes %d, sauvegardes %d, noms %d", n,
			compte("silences"), compte("maintenances"), compte("tokens"), compte("notes_incidents"), compte("sauvegardes"), compte("noms_anciens"))
	}
	if n, _ := purgerTables(ctx, db, m, 0, 0); n != 0 {
		t.Error("durée nulle : rien ne doit partir")
	}
}

// Bande passante par adresse (demande du 30/11) : détail par minute gardé
// 26 h, agrégats par heure 30 jours, quels que soient les réglages.
func TestPurgerTrafic(t *testing.T) {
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
	m := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	if _, err := db.Exec(`INSERT INTO machines(id, nom, statut, cree_le) VALUES (1, 'opnsense', 'approuvee', 1)`); err != nil {
		t.Fatal(err)
	}
	for _, d := range []time.Duration{time.Hour, 25 * time.Hour, 27 * time.Hour, 3 * 24 * time.Hour} {
		ts := m.Add(-d).Truncate(time.Minute).Unix()
		if _, err := db.Exec(`INSERT INTO trafic_minute(machine_id, debut, genre, cle, recu, envoye) VALUES (1, ?, 0, '192.168.1.2', 1, 1)`, ts); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []time.Duration{time.Hour, 29 * 24 * time.Hour, 31 * 24 * time.Hour, 90 * 24 * time.Hour} {
		ts := m.Add(-d).Truncate(time.Hour).Unix()
		if _, err := db.Exec(`INSERT INTO trafic_heure(machine_id, heure, genre, cle, recu, envoye) VALUES (1, ?, 0, '192.168.1.2', 1, 1)`, ts); err != nil {
			t.Fatal(err)
		}
	}
	n, err := purgerTables(ctx, db, m, 180*24*time.Hour, 30*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	var minutes, heures int
	_ = db.QueryRow(`SELECT count(*) FROM trafic_minute`).Scan(&minutes)
	_ = db.QueryRow(`SELECT count(*) FROM trafic_heure`).Scan(&heures)
	if n != 4 || minutes != 2 || heures != 2 {
		t.Errorf("%d lignes retirées ; restent %d minutes (2 attendues), %d heures (2 attendues)", n, minutes, heures)
	}
}

// Au démarrage, les adresses trop longues rangées par une version
// précédente partent en tâche de fond ; les autres lignes restent.
func TestDemarrageRetireAdressesLongues(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	cfg := srvconfig.Defaut()
	cfg.EcouteAgents, cfg.EcouteInterface = portLibre(t), portLibre(t)
	cfg.Donnees, cfg.FichierCle = filepath.Join(dir, "d"), filepath.Join(dir, "cle")
	if err := os.WriteFile(cfg.FichierCle, []byte("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=\n"), 0o400); err != nil {
		t.Fatal(err)
	}
	db, err := base.Ouvrir(filepath.Join(cfg.Donnees, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := base.Migrer(ctx, db, dir); err != nil {
		t.Fatal(err)
	}
	h := time.Now().Truncate(time.Hour).Unix()
	if _, err := db.Exec(`INSERT INTO machines(id, nom, statut, cree_le) VALUES (1, 'opnsense', 'approuvee', 1);
		INSERT INTO trafic_heure(machine_id, heure, genre, cle, recu, envoye) VALUES (1, ?, 0, ?, 1, 1), (1, ?, 0, '192.168.1.2', 1, 1)`,
		h, "fd00::1%"+strings.Repeat("z", 60_000), h); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Demarrer(ctx, cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Arreter()
	var longues, toutes int
	for fin := time.Now().Add(20 * time.Second); time.Now().Before(fin); time.Sleep(20 * time.Millisecond) {
		if err := s.db.QueryRow(`SELECT count(*) FILTER (WHERE octet_length(cle) > 45), count(*) FROM trafic_heure`).Scan(&longues, &toutes); err != nil {
			t.Fatal(err)
		}
		if longues == 0 {
			break
		}
	}
	if longues != 0 || toutes != 1 {
		t.Errorf("restent %d lignes trop longues (0 attendue), %d lignes en tout (1 attendue)", longues, toutes)
	}
}
