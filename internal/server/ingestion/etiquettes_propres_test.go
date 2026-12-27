// SPDX-License-Identifier: GPL-3.0-or-later

package ingestion

import (
	"testing"

	"mirador-stack/internal/server/stockage"
)

// Retour du 27/12 (SPEC § 461) : le lieu et le groupe de la machine
// remplaçaient le site web et le groupe de sauvegardes. Deux séries
// devenaient la même, et une seule était gardée.
func TestEtiquettesPropres(t *testing.T) {
	agent := Machine{Nom: "m1", Type: "linux", Site: "Paris", Env: "prod", Groupe: "Infra"}
	for _, c := range []struct{ nom, etiquette, avant, apres string }{
		{"mirador_web_requetes_total", "site", "a.example.org", "a.example.org"},
		{"mirador_web_octets_total", "site", "-", "-"},
		{"mirador_web_duree_secondes_bucket", "site", "b.example.org", "b.example.org"},
		{"mirador_pbs_groupe_derniere_timestamp_seconds", "groupe", "vm/100", "vm/100"},
		{"mirador_pbs_groupe_info", "groupe", "ct/105", "ct/105"},
		{"mirador_processus_cpu_pourcent", "groupe", "docker:web", "docker:web"},
		// Partout ailleurs, la fiche de la machine décide.
		{"node_load1", "site", "inventé", "Paris"},
		{"node_load1", "groupe", "inventé", "Infra"},
		{"mirador_web_source_info", "site", "inventé", "Paris"},
		{"mirador_web_requetes_total", "groupe", "inventé", "Infra"},
		{"mirador_pbs_groupe_info", "site", "inventé", "Paris"},
		{"mirador_pbs_datastore_groupes", "groupe", "inventé", "Infra"},
		{"mirador_web_requetes_total", "env", "inventé", "prod"},
		{"mirador_processus_cpu_pourcent", "groupe", "", "Infra"},
	} {
		s := &stockage.Serie{Labels: []stockage.Label{{Nom: "__name__", Valeur: c.nom}}}
		if c.avant != "" {
			s.Remplacer(c.etiquette, c.avant)
		}
		if _, ok := etiqueterSerie(agent, nil, s); !ok || s.Valeur(c.etiquette) != c.apres || s.Valeur("instance") != "m1" {
			t.Errorf("%s{%s=%q} : %v", c.nom, c.etiquette, c.avant, s.Labels)
		}
	}
}
