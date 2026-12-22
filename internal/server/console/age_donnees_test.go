// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"
)

// Âge des données (SPEC § 282) : une machine muette depuis plusieurs heures
// reste nommée sur Conteneurs et Inventaire, avec la date de ses données.
func TestAgeDesDonnees(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	// Muettes depuis 5 h : leurs séries s'arrêtent là (25 h de points, un
	// toutes les 30 s).
	fin := 20 * 120
	arret := func(v float64) func(int) float64 {
		return func(k int) float64 {
			if k > fin {
				return math.NaN()
			}
			return v
		}
	}
	s := func(nom string, etq ...string) []string { return append([]string{"__name__", nom}, etq...) }
	b.metriquesSimulees(t, []serieTest{
		{s("node_docker_container_running", "instance", "vivante", "name", "web", "project", "", "state", "running", "restart_policy", "always"), constante(1)},
		{s("node_docker_container_running", "instance", "docker.vieux", "name", "appli", "project", "", "state", "running", "restart_policy", "always"), arret(1)},
		{s("node_docker_up", "instance", "docker.vieux"), arret(1)},
		{s("node_os_info", "instance", "vivante", "pretty_name", "Debian 13"), constante(1)},
		{s("node_os_info", "instance", "docker.vieux", "pretty_name", "Debian 12"), arret(1)},
	})
	b.machinesApprouvees(t, "vivante", "docker.vieux", "sans-docker")
	if _, err := b.c.db.Exec(`UPDATE machines SET version_agent = '0.22.1'`); err != nil {
		t.Fatal(err)
	}
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	if _, corps, _ := b.get(cl, "/containers"); !strings.Contains(corps, "Tous les conteneurs vont bien") || strings.Contains(corps, "Conteneurs inconnus") {
		t.Error("tout le monde répond : aucun avertissement attendu")
	}
	if _, err := b.c.db.Exec(`UPDATE machines SET vu_le = ? WHERE nom <> 'vivante'`, m.Add(-5*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if ms := b.c.muettes(context.Background(), m); len(ms) != 2 {
		t.Fatalf("muettes : %+v", ms)
	}
	_, corps, _ := b.get(cl, "/containers")
	if !strings.Contains(corps, "Conteneurs inconnus sur 1 machine muette :") || !strings.Contains(corps, ">docker.vieux</a> (") {
		t.Error("Conteneurs : la machine Docker muette doit être nommée")
	}
	if strings.Contains(corps, "Tous les conteneurs vont bien") || strings.Contains(corps, ">sans-docker</a> (") {
		t.Error("Conteneurs : ni « tout va bien », ni machine sans Docker")
	}
	if _, corps, _ = b.get(cl, "/containers?machine=vivante"); strings.Contains(corps, "Conteneurs inconnus") {
		t.Error("filtre sur une machine : les autres ne sont pas citées")
	}
	_, corps, _ = b.get(cl, "/inventory")
	if !strings.Contains(corps, "Debian 12") || strings.Count(corps, "muette, relevé il y a ") != 1 {
		t.Error("Inventaire : dernières valeurs connues, avec leur âge")
	}
	if !strings.Contains(corps, "data-page-datee") {
		t.Error("page de mesures : data-page-datee attendu")
	}
	_, corps, _ = b.get(cl, "/machines/docker.vieux")
	if !strings.Contains(corps, "Plus de données depuis ") {
		t.Error("page d'une machine muette : avertissement attendu")
	}
	if _, corps, _ = b.get(cl, "/machines/vivante"); strings.Contains(corps, "Plus de données depuis") {
		t.Error("machine qui répond : pas d'avertissement")
	}
	if _, corps, _ = b.get(cl, "/settings"); strings.Contains(corps, "data-page-datee") {
		t.Error("les réglages ne vieillissent pas")
	}
}
