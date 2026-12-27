// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"
)

// SPEC § 464 : l'état est une étiquette ; l'ancien état reste lisible 5 min.
// Un conteneur relancé n'est plus arrêté dès son premier relevé, et un
// conteneur arrêté n'est plus en marche.
func TestConteneurDernierEtat(t *testing.T) {
	ctx := context.Background()
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	t0 := time.Now().Truncate(time.Minute)
	app := db.Appender(ctx)
	pose := func(nom, etat string, v float64, minutes ...int) {
		for _, m := range minutes {
			l := []string{"__name__", mesureConteneur, "instance", "web", "name", nom, "restart_policy", "always"}
			if etat != "" {
				l = append(l, "state", etat)
			}
			if _, err := app.Append(0, labels.FromStrings(l...), t0.Add(time.Duration(m)*time.Minute).UnixMilli(), v); err != nil {
				t.Fatal(err)
			}
		}
	}
	pose("relance", "exited", 0, -5, -4, -3, -2, -1)
	pose("relance", "running", 1, 0) // relancé à l'instant
	pose("tombe", "running", 1, -4, -3, -2, -1)
	pose("tombe", "exited", 0, 0) // arrêté à l'instant
	pose("stable", "running", 1, -3, -1)
	pose("arrete", "exited", 0, -3, -1)
	pose("ancien", "", 0, -1) // agent qui n'envoyait pas l'état
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	l := NouveauLecteur(db, nil)
	lire := func(expr string) map[string]float64 {
		es, err := l.Instant(ctx, expr, t0.Add(time.Second))
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]float64{}
		for _, e := range es {
			n := e.Etiquettes.Get("name")
			if _, deux := out[n]; deux {
				t.Errorf("%s vu deux fois : %s", n, expr)
			}
			out[n] = e.Valeur
		}
		return out
	}
	const ancienne = `node_docker_container_running{restart_policy=~"always|unless-stopped"} == 0`
	if x := lire(ancienne); len(x) != 4 { // la preuve : « relance » y est encore
		t.Errorf("ancienne règle : %v", x)
	}
	nouvelle, _, ok := corrigerExpr(ancienne)
	x := lire(nouvelle)
	if _, faux := x["relance"]; !ok || faux || len(x) != 3 {
		t.Errorf("règle : %v %v", ok, x)
	}
	for _, f := range []string{"", `instance="web"`} {
		x := lire(ExprConteneurs(f))
		if len(x) != 5 || x["relance"] != 1 || x["tombe"] != 0 || x["stable"] != 1 || x["arrete"] != 0 || x["ancien"] != 0 {
			t.Errorf("état des conteneurs : %v", x)
		}
	}
	// Déjà corrigée, ou modifiée par l'utilisateur : laissée telle quelle.
	for _, e := range []string{nouvelle, `node_docker_container_running{name="x"} == 0 and on (instance) up`} {
		if _, _, ok := corrigerExpr(e); ok {
			t.Errorf("corrigée à tort : %s", e)
		}
	}
}
