// SPDX-License-Identifier: GPL-3.0-or-later

package taches

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/base"
)

func baseEssai(t *testing.T) *sql.DB {
	t.Helper()
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := base.Migrer(context.Background(), db, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	return db
}

// Place d'une machine bornée (SPEC § 307) : ses tâches les plus anciennes
// partent, sauf les suivies ; rien ne change pour les autres machines.
func TestPlaceParEmetteur(t *testing.T) {
	db, ctx := baseEssai(t), context.Background()
	m := time.Now().Add(-48 * time.Hour)
	remplir := func(emetteur string, n int) {
		t.Helper()
		tx, _ := db.Begin()
		for i := range n {
			if _, err := tx.Exec(`INSERT INTO taches_executions(cle, fin, emetteur) VALUES (?, ?, ?)`,
				fmt.Sprintf("%s|systemd|t%04d", emetteur, i), m.Unix()+int64(i), emetteur); err != nil {
				t.Fatal(err)
			}
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	remplir("pc1", maxTachesEmetteur)
	remplir("pc2", 10)
	nombre := func(where string) (n int) {
		_ = db.QueryRow(`SELECT COUNT(DISTINCT cle) FROM taches_executions WHERE ` + where).Scan(&n)
		return n
	}
	var n Noteur
	suivie := func(cle string) bool { return cle == "pc1|systemd|t0000" }
	for i := range 3 { // la première dépasse la limite
		if err := n.NoterDe(ctx, db, fmt.Sprintf("pc1|systemd|neuve%d", i), Releve{Fin: time.Now()}, "pc1", suivie); err != nil {
			t.Fatal(err)
		}
	}
	if x := nombre(`emetteur = 'pc1'`); x != maxTachesEmetteur*9/10+2 {
		t.Errorf("pc1 : %d tâches", x)
	}
	if nombre(`cle = 'pc1|systemd|t0000'`) != 1 || nombre(`cle = 'pc1|systemd|t0001'`) != 0 || nombre(`cle LIKE '%neuve%'`) != 3 {
		t.Error("suivie effacée, plus ancienne gardée, ou nouvelle effacée")
	}
	if nombre(`emetteur = 'pc2'`) != 10 {
		t.Error("autre machine touchée")
	}
	// Fin loin dans le futur : jamais notée ; déjà en base : effacée au ménage.
	_ = n.NoterDe(ctx, db, "pc1|systemd|futur", Releve{Fin: time.Now().Add(1000 * time.Hour)}, "pc1", nil)
	_, _ = db.Exec(`INSERT INTO taches_executions(cle, fin) VALUES ('pc1|systemd|futur2', ?)`, time.Now().Add(1000*time.Hour).Unix())
	if err := n.Oublier(ctx, db, time.Now()); err != nil {
		t.Fatal(err)
	}
	if nombre(`cle LIKE '%futur%'`) != 0 {
		t.Error("exécution dans le futur gardée")
	}
}

// Octets : même limite pour peu de tâches au long détail.
func TestPlaceOctets(t *testing.T) {
	db, ctx := baseEssai(t), context.Background()
	m := time.Now().Add(-48 * time.Hour).Unix()
	for i := range 21 {
		if _, err := db.Exec(`INSERT INTO taches_executions(cle, fin, vms, emetteur) VALUES (?, ?, printf('%.*c', 1048576, 'x'), 'pc1')`, fmt.Sprintf("pc1|pve|t%02d", i), m+int64(i)); err != nil {
			t.Fatal(err)
		}
	}
	var n Noteur
	if err := n.NoterDe(ctx, db, "pc1|pve|neuve", Releve{Fin: time.Now()}, "pc1", nil); err != nil {
		t.Fatal(err)
	}
	var octets int
	_ = db.QueryRow(`SELECT SUM(length(vms)) FROM taches_executions`).Scan(&octets)
	if octets > maxOctetsEmetteur*9/10 || octets < maxOctetsEmetteur*8/10 {
		t.Errorf("%d octets gardés", octets)
	}
}

// Émetteur d'un relevé : l'agent de la machine d'abord, sinon le collecteur.
func TestEmetteurDetectee(t *testing.T) {
	e := func(inst, tache, col string) alertes.Echantillon {
		return alertes.Echantillon{Valeur: 1, Etiquettes: labels.FromStrings("instance", inst, "source", "pve", "tache", tache, "collecteur", col)}
	}
	det, err := Detectees(func(expr string) ([]alertes.Echantillon, error) {
		if expr != "mirador_tache_fin_timestamp_seconds" {
			return nil, nil
		}
		return []alertes.Echantillon{e("pve1", "a", "col"), e("pve1", "a", ""), e("nas", "b", "col")}, nil
	})
	if err != nil || det[CleAgent("pve1", "pve", "a")].Emetteur != "pve1" || det[CleAgent("nas", "pve", "b")].Emetteur != "col" {
		t.Errorf("%v %+v", err, det)
	}
}
