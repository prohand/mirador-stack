// SPDX-License-Identifier: GPL-3.0-or-later

package modeles

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/server/alertes"
)

// Seuils d'OPNsense, du NAS et d'UniFi réglables (SPEC § 587).

// reglesAvant : les règles d'avant, seuil écrit en dur. Avec les valeurs
// d'origine, les nouvelles doivent se déclencher pour les mêmes séries.
var reglesAvant = map[string]string{
	"RouteurCpuEleve":                `100 - cpu_usage_idle{cpu="cpu-total"} > 90`,
	"RouteurMemoireFaible":           `mem_used_percent > 90`,
	"RouteurSwapUtilise":             `swap_used_percent > 50`,
	"RouteurDisquePresquePlein":      `disk_used_percent > 85`,
	"RouteurDisquePlein":             `disk_used_percent > 95`,
	"RouteurTableEtatsPresquePleine": `pf_entries / 605600 > 0.80`,
	"RouteurTableEtatsPleine":        `pf_entries / 605600 > 0.95`,
	"RouteurPertesPaquets":           `ping_percent_packet_loss > 10`,
	"RouteurLatenceElevee":           `ping_average_response_ms > 100`,
	"NasVolumePresquePlein":          `1 - raidFreeSize{job="snmp"} / (raidTotalSize{job="snmp"} > 0) > 0.90`,
	"NasVolumePlein":                 `1 - raidFreeSize{job="snmp"} / (raidTotalSize{job="snmp"} > 0) > 0.97`,
	"NasTemperatureElevee":           `temperature{job="snmp"} > 60`,
	"NasDisqueChaud":                 `diskTemperature{job="snmp"} > 55`,
	"ReseauCpuEleve":                 `unpoller_device_cpu_utilization_ratio > 0.90`,
	"ReseauMemoireSaturee":           `unpoller_device_memory_utilization_ratio > 0.90`,
	"ReseauTemperatureElevee":        `unpoller_device_temperature_celsius > 75`,
}

func TestSeuilsDesEquipements(t *testing.T) {
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	app := db.Appender(context.Background())
	ecrire := func(v float64, paires ...string) {
		if _, err := app.Append(0, labels.FromStrings(paires...), t0.Add(-time.Minute).UnixMilli(), v); err != nil {
			t.Fatal(err)
		}
	}
	// Pour chaque mesure, des valeurs de part et d'autre de chaque seuil.
	valeurs := map[string][]float64{
		"cpu_usage_idle": {5, 9, 11, 80}, "mem_used_percent": {40, 89, 91}, "swap_used_percent": {10, 49, 51},
		"disk_used_percent": {50, 84, 86, 94, 96}, "pf_entries": {1000, 484000, 485000, 575000, 576000},
		"ping_percent_packet_loss": {0, 9, 11}, "ping_average_response_ms": {12, 99, 101},
		"raidFreeSize": {2, 4, 9, 11, 60}, "temperature": {40, 59, 61}, "diskTemperature": {35, 54, 56},
		"unpoller_device_cpu_utilization_ratio": {0.2, 0.89, 0.91}, "unpoller_device_memory_utilization_ratio": {0.2, 0.89, 0.91},
		"unpoller_device_temperature_celsius": {50, 74, 76},
	}
	for nom, vs := range valeurs {
		for i, v := range vs {
			inst := "m" + string(rune('0'+i))
			ecrire(v, "__name__", nom, "instance", inst, "job", "snmp", "cpu", "cpu-total")
		}
	}
	for i := range 5 {
		inst := "m" + string(rune('0'+i))
		ecrire(100, "__name__", "raidTotalSize", "instance", inst, "job", "snmp", "cpu", "cpu-total")
		for _, nom := range []string{"opnsense", "synology", "unifi"} {
			for _, p := range Trouver(nom).Parametres {
				ecrire(p.Defaut, "__name__", alertes.SerieSeuilModele, "instance", inst, "modele", nom, "parametre", p.Nom)
			}
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	lect := alertes.NouveauLecteur(db, nil)
	series := func(expr string) (out []string) {
		ech, err := lect.Instant(context.Background(), expr, t0)
		if err != nil {
			t.Fatalf("%s : %v", expr, err)
		}
		for _, e := range ech {
			out = append(out, e.Etiquettes.DropMetricName().String())
		}
		slices.Sort(out)
		return out
	}
	n := 0
	for _, nom := range []string{"opnsense", "synology", "unifi"} {
		m := Trouver(nom)
		for _, r := range m.Regles {
			avant, ok := reglesAvant[r.Nom]
			if !ok {
				continue
			}
			n++
			a, b := series(avant), series(m.ExprRegle(r))
			if len(a) == 0 || !slices.Equal(a, b) {
				t.Errorf("%s : alertes changées\navant : %v\naprès : %v", r.Nom, a, b)
			}
			// « Régler » propose un seul seuil, jamais la taille de la table.
			if ps := m.ParametresRegle(r.Nom); len(ps) != 1 || ps[0].Nom == "table_etats" {
				t.Errorf("%s : seuils %v", r.Nom, ps)
			}
		}
	}
	if n != len(reglesAvant) {
		t.Errorf("%d règles trouvées sur %d", n, len(reglesAvant))
	}
}

// Un paramètre peut aussi diviser (une taille), rien d'autre.
func TestParametreDiviseur(t *testing.T) {
	m := &Modele{Version: 1, Nom: "test", Titre: "Test", Parametres: []Parametre{
		{Nom: "taille", Titre: "Taille", Defaut: 10, Min: 1, Max: 100}, {Nom: "seuil", Titre: "Seuil", Defaut: 10, Min: 1, Max: 100}}}
	for expr, bon := range map[string]bool{"100 * x / $taille > $seuil": true, "x * $taille > $seuil": false, "$taille / x > $seuil": false, "x - $taille > 1": false} {
		m.Regles = []RegleModele{{Nom: "TestRegle", Expr: expr, Gravite: "warning"}}
		if err := m.Valider(); (err == nil) != bon {
			t.Errorf("%q : %v", expr, err)
		} else if err != nil && !strings.Contains(err.Error(), "division") {
			t.Errorf("%q : message %v", expr, err)
		}
	}
}
