// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// DisqueLent (retour du 29/11) : un disque lent et ses partitions ne font
// sonner qu'une alerte, celle du disque entier. Tous les noms courants de
// disques entiers restent surveillés.
func TestDisqueLentDisquesEntiers(t *testing.T) {
	ctx := context.Background()
	donnees := tsdbTest(t)
	t0 := time.Now().Truncate(time.Minute).Add(-30 * time.Minute)
	fin := t0.Add(20 * time.Minute)
	entiers := []string{"sda", "vdb", "xvda", "nvme0n1", "mmcblk0", "md0", "dm-0", "sdaa"}
	partitions := []string{"sda1", "sda3", "vdb1", "xvda2", "nvme0n1p1", "mmcblk0p2", "sdaa12"}
	app := donnees.Appender(ctx)
	for ts := t0; !ts.After(fin); ts = ts.Add(15 * time.Second) {
		s := ts.Sub(t0).Seconds()
		for _, d := range append(append([]string{}, entiers...), partitions...) {
			serie := func(nom string) labels.Labels {
				return labels.FromStrings("__name__", nom, "device", d, "instance", "web")
			}
			// 10 opérations par seconde, 0,5 s chacune : très lent partout.
			_, _ = app.Append(0, serie("node_disk_reads_completed_total"), ts.UnixMilli(), 5*s)
			_, _ = app.Append(0, serie("node_disk_writes_completed_total"), ts.UnixMilli(), 5*s)
			_, _ = app.Append(0, serie("node_disk_read_time_seconds_total"), ts.UnixMilli(), 2.5*s)
			_, _ = app.Append(0, serie("node_disk_write_time_seconds_total"), ts.UnixMilli(), 2.5*s)
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	m, err := Nouveau(ctx, Options{DB: baseTest(t), Donnees: donnees})
	if err != nil {
		t.Fatal(err)
	}
	res, err := m.requete(ctx, exprDisqueLent, fin)
	if err != nil {
		t.Fatal(err)
	}
	var vus []string
	for _, r := range res {
		vus = append(vus, r.etq.Get("device"))
		if r.valeur < 0.49 || r.valeur > 0.51 {
			t.Errorf("%s : latence %v, 0,5 s attendue", r.etq.Get("device"), r.valeur)
		}
	}
	sort.Strings(vus)
	attendus := append([]string{}, entiers...)
	sort.Strings(attendus)
	if strings.Join(vus, ",") != strings.Join(attendus, ",") {
		t.Fatalf("disques en alerte : %v\nattendus : %v", vus, attendus)
	}
	// L'ancienne expression (0.6.36) sonnait aussi pour chaque partition.
	if res, _ := m.requete(ctx, exprDisqueLent0636, fin); len(res) != len(entiers)+len(partitions) {
		t.Errorf("ancienne expression : %d alertes", len(res))
	}
}

// La règle posée par la 0.6.36 est corrigée au démarrage ; une règle
// modifiée par l'utilisateur n'est pas touchée.
func TestDisqueLentCorrigeeEnBase(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	maintenant := time.Unix(1_800_000_000, 0)
	var ancienne Regle
	for _, r := range ReglesMirador() {
		if r.Nom == "DisqueLent" {
			ancienne = r
		}
	}
	if ancienne.Expr != exprDisqueLent {
		t.Fatalf("défaut de DisqueLent : %s", ancienne.Expr)
	}
	ancienne.Expr = exprDisqueLent0636
	modifiee := ancienne
	modifiee.Nom, modifiee.Expr = "DisqueLentPerso", strings.Replace(exprDisqueLent0636, "0.2", "0.5", 1)
	if _, err := Enregistrer(ctx, db, []Regle{ancienne, modifiee}, "mirador", maintenant); err != nil {
		t.Fatal(err)
	}
	if n, err := CorrigerRegles(ctx, db, maintenant); err != nil || n != 1 {
		t.Fatalf("corrigées : %d, %v", n, err)
	}
	rs, _ := ListerRegles(ctx, db)
	for _, r := range rs {
		switch r.Nom {
		case "DisqueLent":
			if r.Expr != exprDisqueLent || !strings.Contains(r.Note, "disques entiers") {
				t.Errorf("pas corrigée : %s (%s)", r.Expr, r.Note)
			}
		case "DisqueLentPerso":
			if strings.Contains(r.Expr, "device!~") {
				t.Error("règle modifiée par l'utilisateur corrigée quand même")
			}
		}
	}
}
