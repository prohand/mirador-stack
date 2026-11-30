// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// ConteneurTresBavard (demande du 30/11) : désactivée par défaut, groupe
// « hote », avertissement, 30 min ; expression valide qui ne voit que le
// conteneur au-dessus de 50 Mbit/s (reçu + envoyé).
func TestRegleConteneurTresBavard(t *testing.T) {
	var r *Regle
	for _, x := range ReglesMirador() {
		if x.Nom == "ConteneurTresBavard" {
			r = &x
		}
	}
	if r == nil {
		t.Fatal("règle absente")
	}
	if r.Active || r.Groupe != "hote" || r.Gravite != Avertissement || time.Duration(r.Pour) != 30*time.Minute {
		t.Errorf("règle : active %v, groupe %s, gravité %s, pour %v", r.Active, r.Groupe, r.Gravite, time.Duration(r.Pour))
	}
	if _, err := AnalyserExpr(r.Expr); err != nil {
		t.Fatal(err)
	}
	if Libelle(r.Nom) != "Conteneur très bavard (réseau)" {
		t.Errorf("libellé : %q", Libelle(r.Nom))
	}
	ctx := context.Background()
	donnees := tsdbTest(t)
	t0 := time.Now().Truncate(time.Minute).Add(-time.Hour)
	compteur := func(bps float64) func(time.Time) float64 {
		return func(x time.Time) float64 { return float64(x.Sub(t0)/time.Second) * bps / 8 }
	}
	serie := func(nom, ct string) labels.Labels {
		return labels.FromStrings("__name__", nom, "instance", "web1", "name", ct, "project", "p")
	}
	// gros : 40 + 20 Mbit/s ; petit : 30 + 10.
	ecrirePoints(t, donnees, serie("node_docker_container_network_receive_bytes_total", "gros"), t0, t0.Add(time.Hour), 30*time.Second, compteur(40e6))
	ecrirePoints(t, donnees, serie("node_docker_container_network_transmit_bytes_total", "gros"), t0, t0.Add(time.Hour), 30*time.Second, compteur(20e6))
	ecrirePoints(t, donnees, serie("node_docker_container_network_receive_bytes_total", "petit"), t0, t0.Add(time.Hour), 30*time.Second, compteur(30e6))
	ecrirePoints(t, donnees, serie("node_docker_container_network_transmit_bytes_total", "petit"), t0, t0.Add(time.Hour), 30*time.Second, compteur(10e6))
	m, err := Nouveau(ctx, Options{DB: baseTest(t), Donnees: donnees})
	if err != nil {
		t.Fatal(err)
	}
	res, err := m.requete(ctx, r.Expr, t0.Add(50*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].etq.Get("name") != "gros" {
		t.Fatalf("conteneur bavard : %+v", res)
	}
}
