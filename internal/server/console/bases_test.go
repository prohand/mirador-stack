// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/collecteur/prom"
	"mirador-stack/internal/server/alertes"
)

// Relevés de testdata/bases : vraies pages de postgres_exporter 0.21.1
// (PostgreSQL 16) et mysqld_exporter 0.21.0 (MariaDB 10.11), avec les filtres
// « Garder » proposés : principal, copie coupée, base arrêtée.
func releveBase(t *testing.T, fichier string) *metrics.Batch {
	t.Helper()
	f, err := os.Open("testdata/bases/" + fichier + ".txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var b metrics.Batch
	if bl, err := prom.Analyser(f, &b, nil, 2000); err != nil || bl.Coupees > 0 || bl.Series == 0 {
		t.Fatalf("%s : %+v (%v)", fichier, bl, err)
	}
	return &b
}

// bancBases : une machine par relevé ; changer donne une autre valeur à une série.
func bancBases(t *testing.T, changer func(machine, nom string, v float64, minute int) float64, relevesPar map[string]string) *banc {
	t.Helper()
	var machines []string
	for m := range relevesPar {
		machines = append(machines, m)
	}
	slices.Sort(machines)
	b, serie := bancMesures(t, machines...)
	m := b.h.maintenant()
	for minute := -6; minute <= 0; minute++ {
		b.h.avancer(m.Add(time.Duration(minute) * time.Minute).Sub(b.h.maintenant()))
		for _, machine := range machines {
			job := "postgres"
			for _, j := range []string{"mariadb", "redis", "valkey", "mongodb"} {
				if strings.HasPrefix(relevesPar[machine], j) {
					job = strings.Replace(j, "mariadb", "mysql", 1)
				}
			}
			for _, x := range releveBase(t, relevesPar[machine]).Samples {
				etq := []string{"__name__", x.Name, "instance", machine, "job", job}
				for _, l := range x.Labels[:x.N] {
					if l.Value != "" {
						etq = append(etq, l.Name, l.Value)
					}
				}
				serie(changer(machine, x.Name, x.Value, minute), etq...)
			}
		}
	}
	return b
}

func pareilBase(_, _ string, v float64, _ int) float64 { return v }

func TestBasesDeDonnees(t *testing.T) {
	b := bancBases(t, func(machine, nom string, v float64, minute int) float64 {
		switch {
		case machine == "pg2" && nom == "pg_replication_lag_seconds":
			return 900
		case machine == "my1" && nom == "mysql_global_status_threads_connected":
			return 38 // sur 40
		case machine == "my1" && nom == "mysql_global_status_queries":
			return float64(minute+10) * 600 // 10 par seconde
		case machine == "pg1" && nom == "pg_stat_activity_max_tx_duration" && v > 0:
			return 7200
		}
		return v
	}, map[string]string{"pg1": "postgres", "pg2": "postgres-copie-coupee", "pg3": "postgres-arretee", "my1": "mariadb", "my2": "mariadb-copie-arretee"})
	t0 := b.h.maintenant()
	var l []string
	for _, x := range b.c.lireBases(t.Context(), "fr", t0) {
		s := fmt.Sprintf("%s %s %s %s :", x.Machine, x.Moteur, x.Version, x.Etat)
		for _, r := range x.Raisons {
			s += " " + r.Texte + " " + r.Detail + " ;"
		}
		l = append(l, s)
		if x.Machine == "my1" && (x.Requetes <= 1 || x.Part() != 95) {
			t.Errorf("my1 : %v /s, %v %%", x.Requetes, x.Part())
		}
		if x.Machine == "pg1" && (x.Max != 30 || x.Connexions < 1 || x.Taille == 0 || len(x.Replication) != 0) {
			t.Errorf("pg1 : %+v", x)
		}
	}
	voulu := `my2 MariaDB 10.11.14 erreur : copie arrêtée 127.0.0.1 ;
pg3 PostgreSQL  erreur : l'exporteur répond, pas la base : arrêtée, pleine, ou mot de passe refusé  ;
my1 MariaDB 10.11.14 attention : connexions presque toutes prises  ;
pg1 PostgreSQL 16.16 attention : transaction oubliée depuis 2 h ;
pg2 PostgreSQL 16.16 attention : copie en retard 15 min ;`
	if got := strings.Join(l, "\n"); got != voulu {
		t.Errorf("bases :\n%s", got)
	}

	// Les alertes fournies disent la même chose.
	var alertees []string
	for _, r := range alertes.ReglesMirador() {
		if r.Groupe != "bases" {
			continue
		}
		ech, err := b.c.instant(t.Context(), r.Expr, t0)
		if err != nil {
			t.Fatalf("%s : %v", r.Nom, err)
		}
		for _, e := range ech {
			alertees = append(alertees, e.Etiquettes.Get("instance")+" "+r.Nom)
		}
	}
	slices.Sort(alertees)
	if got := strings.Join(alertees, ", "); got != "my1 BaseConnexionsPresquePleines, my2 BaseCopieArretee, pg1 BaseTransactionOubliee, pg2 BaseCopieEnRetard, pg3 BaseInjoignable" {
		t.Errorf("alertes : %s", got)
	}

	b.c.noterBases(t.Context(), t0)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, cheminBases)
	pageContient(t, corps, []string{`href="/databases"`, "copie arrêtée", "38 / 40", "Suivre une base", "GRANT pg_monitor", "/dashboards/bases-de-donnees?instance=pg1"}, nil)
	if code, corps, _ := b.get(c, "/dashboards/bases-de-donnees?instance=pg1"); code != 200 || !strings.Contains(corps, "Plus longue transaction") {
		t.Errorf("tableau : %d", code)
	}
}

// Rien à signaler sur un relevé sain, et une base muette reste montrée un jour.
func TestBasesSaines(t *testing.T) {
	b := bancBases(t, pareilBase, map[string]string{"pg1": "postgres", "my1": "mariadb"})
	for _, x := range b.c.lireBases(t.Context(), "fr", b.h.maintenant()) {
		if x.Etat != "ok" || len(x.Raisons) != 0 {
			t.Errorf("%+v", x)
		}
	}
	b.h.avancer(2 * time.Hour)
	for _, x := range b.c.lireBases(t.Context(), "fr", b.h.maintenant()) {
		if x.Etat != "gris" || !x.Muette {
			t.Errorf("%+v", x)
		}
	}
	b.h.avancer(24 * time.Hour)
	if l := b.c.lireBases(t.Context(), "fr", b.h.maintenant()); len(l) != 0 {
		t.Errorf("%+v", l)
	}
}

// Sans base : page d'aide, pas d'entrée au menu. Filtres acceptés par le collecteur.
func TestBasesAucune(t *testing.T) {
	b, _ := bancMesures(t, "web1")
	b.c.noterBases(t.Context(), b.h.maintenant())
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, cheminBases)
	pageContient(t, corps, []string{"Suivre une base", "Il faut un collecteur"}, []string{`class="grille-apps"`})
	if _, corps, _ := b.get(c, "/"); strings.Contains(corps, `href="/databases"`) {
		t.Error("entrée du menu sans base")
	}
	for _, f := range []string{garderPostgres, garderMySQL} {
		if len(f) > 200 {
			t.Errorf("filtre trop long (%d) : %s", len(f), f)
		}
	}
}
