// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/http/httptest"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/taches"
)

// Gros parc (SPEC § 625) : la fiche d'une machine ne lit que les tâches de
// cette machine, avec leur historique ; les autres ne sont ni relevées ni
// relues dans la base.
func TestFicheMachineSesTachesSeulement(t *testing.T) {
	b, serie := bancMesures(t, "web1", "web2")
	m := b.h.maintenant()
	fin := m.Add(-2 * time.Hour)
	for _, machine := range []string{"web1", "web2"} {
		for _, nom := range []string{"menage.timer", "rapport.timer"} {
			serie(float64(fin.Unix()), "__name__", "mirador_tache_fin_timestamp_seconds", "instance", machine, "source", "systemd", "tache", nom)
			serie(0, "__name__", "mirador_tache_code", "instance", machine, "source", "systemd", "tache", nom)
			for j := range 4 {
				b.executer(t, `INSERT INTO taches_executions(cle, fin, debut, code) VALUES (?, ?, 0, 0)`, taches.CleAgent(machine, "systemd", nom), fin.Add(-time.Duration(j)*24*time.Hour).Unix())
			}
		}
		if err := taches.Suivre(t.Context(), b.db, taches.Tache{Source: "systemd", Machine: machine, Nom: "menage.timer", Periode: 24 * time.Hour, Marge: time.Hour, Gravite: "warning"}, m.Add(-48*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	q := &req{r: httptest.NewRequest("GET", "/machines/web1", nil), t: m, l: i18n.FR}
	d := b.c.tachesMachine(q, "web1")
	if d == nil || len(d.Suivies) != 1 || len(d.Detectees) != 1 || len(d.Suivies[0].Frise) == 0 || len(d.Detectees[0].Frise) == 0 {
		t.Fatalf("tâches de web1 : %+v", d)
	}
	for k := range d.det {
		if d.det[k].Machine != "web1" {
			t.Errorf("relevé lu pour rien : %s", k)
		}
	}
	if len(d.hist) != 2 || len(d.hist["web1|systemd|menage.timer"]) != 4 {
		t.Errorf("historique lu : %d tâches, 2 attendues (%v)", len(d.hist), d.hist)
	}
	// Tout le parc : suivie et détectée à la fois, comptée une fois.
	if d := b.c.donneesTaches(q, ""); len(d.Suivies) != 2 || len(d.Detectees) != 2 || len(d.hist["web2|systemd|menage.timer"]) != 4 {
		t.Errorf("parc : %d suivies, %d détectées", len(d.Suivies), len(d.Detectees))
	}
}
