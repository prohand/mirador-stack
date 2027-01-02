// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"strconv"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/stockage"
)

// Plus de 2 000 conteneurs dans le parc : les alertes de conteneurs restent
// réunies, l'aiguillage les voit tous avec leurs dépendances (SPEC § 625).
func TestChercheurConteneursGrosParc(t *testing.T) {
	s := serveurSansEcoute(t)
	const nb = alertes.LecteurSeriesMax + 1
	quand := time.Now().Add(-time.Minute).UnixMilli()
	var ss []stockage.Serie
	for n := range nb {
		for _, nom := range []string{"node_docker_container_restart_count", "node_docker_container_compose_info"} {
			ss = append(ss, stockage.Serie{Labels: []stockage.Label{{Nom: "__name__", Valeur: nom}, {Nom: "depends_on", Valeur: "base"}, {Nom: "instance", Valeur: "web1"},
				{Nom: "name", Valeur: "app" + strconv.Itoa(n)}, {Nom: "project", Valeur: "site"}, {Nom: "service", Valeur: "app"}}, Points: []stockage.Point{{T: quand, V: 1}}})
		}
	}
	if err := s.met.Ecrire(t.Context(), ss); err != nil {
		t.Fatal(err)
	}
	cts, err := s.chercheurConteneurs()(t.Context())
	if err != nil || len(cts) != nb || cts[0].DependsOn != "base" {
		t.Fatalf("%d conteneurs, %d attendus (%v)", len(cts), nb, err)
	}
}
