// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Bugs n° 6 et 24 du 25/12, même défaut dans le MSI : relancé avec ses
// propriétés (GPO), il effaçait les réglages posés à la main dans agent.conf
// et renvoyait les journaux malgré SANSLOGS=1.
func TestRevue2512MSIGardeLesReglages(t *testing.T) {
	conf := t.TempDir()
	etat := filepath.Join(conf, "donnees")
	_ = os.MkdirAll(etat, 0o750)
	ancien := "MIRADOR_NOM=pc-01\nMIRADOR_JOURNAL=non\nMIRADOR_METRIQUES=oui\nMIRADOR_CHECKS=non\n" +
		"MIRADOR_CLE_FUTURE=x\nMIRADOR_FICHIER_TOKEN=/ailleurs\nMIRADOR_URL_LOGS=https://ancien.exemple/logs\n"
	if err := os.WriteFile(filepath.Join(conf, "agent.conf"), []byte(ancien), 0o600); err != nil {
		t.Fatal(err)
	}
	p := parametresMSI{Serveur: "https://mirador.exemple", Jeton: "mirador_enrol_" + strings.Repeat("a", 43)}
	plan, err := preparerMSI(p, conf, etat, "PC-01")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range []string{"\nMIRADOR_CHECKS=non\n", "\nMIRADOR_JOURNAL=non\n", "\nMIRADOR_METRIQUES=oui\n"} {
		if strings.Count(plan.conf, l) != 1 {
			t.Errorf("attendu une fois %q :\n%s", l, plan.conf)
		}
	}
	for _, l := range []string{"CLE_FUTURE", "FICHIER_TOKEN", "URL_LOGS"} {
		if strings.Contains(plan.conf, l) {
			t.Errorf("%s repris à tort :\n%s", l, plan.conf)
		}
	}
	// Propriété donnée : elle l'emporte, dans les deux sens.
	p.SansLogs, p.SansMetriques = "0", "1"
	plan, err = preparerMSI(p, conf, etat, "PC-01")
	if err != nil || !strings.Contains(plan.conf, "MIRADOR_JOURNAL=oui\n") || !strings.Contains(plan.conf, "MIRADOR_METRIQUES=non\n") {
		t.Fatalf("propriétés : %v\n%s", err, plan.conf)
	}
}
