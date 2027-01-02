// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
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

// Plus de 2 000 conteneurs : leurs courbes, leurs noms dans la page
// Applications, leurs liens de dépendance et la recherche restent là.
func TestPlusDe2000Conteneurs(t *testing.T) {
	b, _ := bancMesures(t, "web1")
	m := b.h.maintenant()
	app := b.mesures.(*tsdb.DB).Appender(t.Context())
	ajout := func(v float64, quand time.Time, nom, conteneur string) {
		t.Helper()
		if _, err := app.Append(0, labels.FromStrings("__name__", nom, "instance", "web1", "name", conteneur, "project", "site"), quand.UnixMilli(), v); err != nil {
			t.Fatal(err)
		}
	}
	const nb = alertes.LecteurSeriesMax + 1
	for n := range nb {
		nom := "app" + strconv.Itoa(n)
		ajout(1, m.Add(-time.Minute), "node_docker_container_running", nom)
		// Une heure de processeur : deux points au moins par courbe.
		for i := range 11 {
			ajout(float64(i), m.Add(time.Duration(i-11)*5*time.Minute), "node_docker_container_cpu_seconds_total", nom)
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	if n := len(b.c.etincellesConteneurs(t.Context(), m)); n != nb {
		t.Errorf("courbes : %d, %d attendues", n, nb)
	}
	if n := len(b.c.conteneursConnus(t.Context(), m)); n != nb {
		t.Errorf("page Applications : %d conteneurs, %d attendus", n, nb)
	}
	q := &req{r: httptest.NewRequest("GET", "/network-map", nil), t: m, l: i18n.FR}
	if n := len(b.c.lireParcLie(t.Context(), q).conteneurs["web1"]); n != nb {
		t.Errorf("dépendances : %d conteneurs, %d attendus", n, nb)
	}
}
