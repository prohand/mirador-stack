// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/flotte"
)

// Conteneur supprimé (SPEC § 560) : la page dit quand il a été vu ; un nom
// jamais vu reste introuvable.
func TestConteneurDisparu(t *testing.T) {
	b := nouveauBanc(t)
	b.metriquesSimulees(t, []serieTest{
		{[]string{"__name__", "node_docker_container_running", "instance", "web1", "name", "la"}, constante(1)},
		{[]string{"__name__", "node_docker_container_running", "instance", "web1", "name", "ancien"}, func(k int) float64 {
			if k < 60 {
				return math.NaN()
			}
			return 1
		}},
	})
	b.machinesApprouvees(t, "web1")
	b.h.avancer(2 * time.Hour)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	code, corps, _ := b.get(cl, "/containers/web1/ancien")
	if code != 200 {
		t.Fatalf("code %d", code)
	}
	for _, x := range []string{"</span>ancien</h1>", "est plus là</h2>", "Vu pour la dernière fois sur web1 le", `href="/containers?machine=web1"`, `href="/machines/web1"`, "container=ancien&amp;host=web1&amp;periode=30d"} {
		if !strings.Contains(corps, x) {
			t.Errorf("%q absent", x)
		}
	}
	for _, x := range []string{"/containers/web1/jamais", "/containers/inconnue/ancien", "/containers/web1/" + `%22%7D%20or%20vector(1)%23`} {
		if code, _, _ := b.get(cl, x); code != 404 {
			t.Errorf("%s : code %d", x, code)
		}
	}
}

// Fiche machine (SPEC § 559) : arrêts et tâches relancées, avec leur cause.
func TestErreursAgentFiche(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	m := b.h.maintenant()
	b.machinesApprouvees(t, "web1")
	cl, secret := b.premierAdmin("admin", mdpAdmin)
	if _, corps, _ := b.get(cl, "/machines/web1"); strings.Contains(corps, `id="erreurs-agent"`) {
		t.Error("bloc montré sans erreur")
	}
	id, err := flotte.IDMachine(ctx, b.db, "web1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := flotte.NoterIncidents(ctx, b.db, id, []protocole.Incident{
		{Cause: protocole.IncidentErreur, Le: m.Add(-3 * time.Hour).Unix(), Repris: m.Add(-3*time.Hour + 5*time.Minute).Unix(), Detail: "panic: <b>x</b> (agent.lire)", Version: "0.56.0 (go)"},
		{Cause: protocole.IncidentTache, Le: m.Add(-time.Hour).Unix(), Tache: "SNMP : fw"},
	}, m); err != nil {
		t.Fatal(err)
	}
	code, corps, _ := b.get(cl, "/machines/web1")
	if code != 200 {
		t.Fatalf("code %d", code)
	}
	for _, x := range []string{`id="erreurs-agent" open`, "Erreurs de l", "Arrêt imprévu", "erreur du programme", "5 min", "panic: &lt;b&gt;x&lt;/b&gt; (agent.lire)", "SNMP : fw", "relancée toute seule", "2 erreurs de l&#39;agent en 24 h"} {
		if !strings.Contains(corps, x) {
			t.Errorf("%q absent", x)
		}
	}
	b.h.avancer(48 * time.Hour)
	cl = b.connecter("admin", mdpAdmin, secret)
	if _, corps, _ = b.get(cl, "/machines/web1"); !strings.Contains(corps, `id="erreurs-agent"`) || strings.Contains(corps, `id="erreurs-agent" open`) {
		t.Error("après deux jours : bloc gardé, fermé")
	}
}
