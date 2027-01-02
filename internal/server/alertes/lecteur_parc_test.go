// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// Une machine à son quota (2 000 séries d'un nom) et une série d'une autre
// machine : Instant refuse toujours, InstantParc lit tout.
func TestInstantParc(t *testing.T) {
	db := tsdbTest(t)
	m := time.Now().Truncate(time.Minute)
	app := db.Appender(context.Background())
	ajout := func(instance, tache string, v float64) {
		if _, err := app.Append(0, labels.FromStrings("__name__", "mirador_tache_code", "instance", instance, "source", "systemd", "tache", tache), m.UnixMilli(), v); err != nil {
			t.Fatal(err)
		}
	}
	for n := range LecteurSeriesMax {
		ajout("bavarde", "x"+strconv.Itoa(n), 0)
	}
	ajout("web1", "sauvegarde", 3)
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	l := NouveauLecteur(db, nil)
	if _, err := l.Instant(context.Background(), "mirador_tache_code", m); err == nil || !strings.Contains(err.Error(), "trop de séries") {
		t.Fatalf("Instant : la limite doit rester (%v)", err)
	}
	ech, err := l.InstantParc(context.Background(), "mirador_tache_code", m)
	if err != nil || len(ech) != LecteurSeriesMax+1 {
		t.Fatalf("InstantParc : %d séries, %v", len(ech), err)
	}
	// Le langage restreint vaut aussi pour InstantParc.
	if _, err := l.InstantParc(context.Background(), "mirador_tache_code @ 0", m); err == nil {
		t.Error("InstantParc : « @ » accepté")
	}
}

// Courbes de tout un parc : Plage refuse plus de 2 000 séries, PlageParc les
// rend toutes (SPEC § 625).
func TestPlageParc(t *testing.T) {
	db := tsdbTest(t)
	m := time.Now().Truncate(time.Minute)
	app := db.Appender(context.Background())
	for n := range LecteurSeriesMax + 1 {
		if _, err := app.Append(0, labels.FromStrings("__name__", "node_docker_container_running", "instance", "web1", "name", "app"+strconv.Itoa(n)), m.UnixMilli(), 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	l := NouveauLecteur(db, nil)
	if _, _, err := l.Plage(context.Background(), "node_docker_container_running", m.Add(-time.Hour), m, 30*time.Minute); err == nil || !strings.Contains(err.Error(), "trop de séries") {
		t.Fatalf("Plage : la limite doit rester (%v)", err)
	}
	cs, _, err := l.PlageParc(context.Background(), "node_docker_container_running", m.Add(-time.Hour), m, 30*time.Minute)
	if err != nil || len(cs) != LecteurSeriesMax+1 {
		t.Fatalf("PlageParc : %d courbes, %v", len(cs), err)
	}
}
