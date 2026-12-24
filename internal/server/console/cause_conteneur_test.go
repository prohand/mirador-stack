// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// Alerte de mémoire d'un conteneur (SPEC § 333) : le conteneur en cause, pas
// les plus gros processus de la machine.
func TestAlerteMemoireConteneur(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	m := b.h.maintenant()
	const mo = 1 << 20
	ct := func(serie, nom string, v float64) serieTest {
		return serieTest{etq: []string{"__name__", serie, "instance", "web1", "name", nom, "project", "p"}, f: constante(v)}
	}
	b.metriquesSimulees(t, []serieTest{
		{etq: []string{"__name__", "mirador_processus_memoire_octets", "instance", "web1", "rang", "1", "nom", "GrosProcessus", "groupe", "docker abc"}, f: constante(490 * mo)},
		ct("node_docker_container_memory_bytes", "appli", 285*mo), ct("node_docker_container_memory_limit_bytes", "appli", 300*mo),
		ct("node_docker_container_memory_bytes", "autre", 900*mo), ct("node_docker_container_memory_limit_bytes", "autre", 1000*mo),
		{etq: []string{"__name__", "mirador_pve_invite_memoire_octets", "instance", "web1", "id", "101", "type", "lxc"}, f: constante(97 * mo)},
		{etq: []string{"__name__", "mirador_pve_invite_memoire_max_octets", "instance", "web1", "id", "101", "type", "lxc"}, f: constante(100 * mo)},
	})
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	page := func(regle, etiquettes string) string {
		t.Helper()
		debut := m.Add(-time.Hour).UnixMilli()
		r, err := b.c.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le) VALUES (?, ?, 'warning', 'active', ?, ?)`,
			regle, `{"alertname":"`+regle+`","instance":"web1"`+etiquettes+`}`, debut, debut)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := r.LastInsertId()
		code, corps, _ := b.get(cl, "/alerts/"+strconv.FormatInt(id, 10))
		if code != 200 {
			t.Fatalf("page : %d", code)
		}
		return corps
	}
	corps := page("DockerConteneurMemoireSaturee", `,"name":"appli","project":"p"`)
	for _, x := range []string{"</a> · appli</h1>", "Conteneur en cause", `href="/containers/web1/appli"`, "285,0 Mo sur 300,0 Mo", "95\u00a0%", "Maintenant"} {
		if !strings.Contains(corps, x) {
			t.Errorf("alerte Docker : %q absent", x)
		}
	}
	if strings.Contains(corps, "GrosProcessus") || strings.Contains(corps, "900,0 Mo") {
		t.Error("alerte Docker : processus de la machine ou autre conteneur montré")
	}
	// Mémoire de la machine : les processus, comme avant.
	if corps = page("LinuxMemoireFaible", ""); !strings.Contains(corps, "GrosProcessus") || strings.Contains(corps, "Conteneur en cause") {
		t.Error("alerte de la machine : processus attendus")
	}
}

func TestConteneurDeLAlerte(t *testing.T) {
	for _, x := range []struct {
		etq  labels.Labels
		expr string
		nom  string
	}{
		{labels.FromStrings("name", "appli"), "node_docker_container_oom_killed == 1", "appli"},
		{labels.FromStrings("name", "nginx.service"), "node_systemd_unit_state == 1", ""},
		{labels.FromStrings("id", "101", "nom", "dns", "type", "lxc"), `mirador_pve_invite_memoire_octets{type="lxc"} > 1`, "dns (101)"},
		{labels.FromStrings("id", "102", "type", "qemu"), "mirador_pve_invite_memoire_octets > 1", ""},
		{labels.FromStrings("instance", "web1"), "node_docker_up == 0", ""},
	} {
		ct := conteneurDeLAlerte(x.etq, x.expr)
		if (ct == nil) != (x.nom == "") || ct != nil && ct.nom != x.nom {
			t.Errorf("%s : %+v, %q attendu", x.expr, ct, x.nom)
		}
	}
}
