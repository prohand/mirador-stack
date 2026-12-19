// SPDX-License-Identifier: GPL-3.0-or-later

package collecteur

import (
	"testing"

	"mirador-stack/internal/agent/config"
)

// Retour du 22/11 : la tuile du collecteur n'avait pas les jauges des
// machines à agent. Il mesure aussi le CPU, la mémoire et les disques de
// sa machine (mêmes séries node_* que l'agent).
func TestCollecteursMachine(t *testing.T) {
	noms := map[string]bool{}
	for _, c := range Collecteurs(config.Agent{RacineProc: "/proc"}) {
		noms[c.Nom()] = true
	}
	for _, n := range []string{"collecteur", "adresses", "cpu", "charge", "memoire", "disques", "reseau", "fs", "uname"} {
		if !noms[n] {
			t.Errorf("collecteur %q absent", n)
		}
	}
}

// Voisins ARP / NDP (SPEC § 163) : lus par le collecteur comme par l'agent,
// seulement quand le serveur a posé « ipam_voisins ».
func TestCollecteursVoisins(t *testing.T) {
	avec := func(cfg config.Agent) bool {
		for _, c := range Collecteurs(cfg) {
			if c.Nom() == "voisins" {
				return true
			}
		}
		return false
	}
	if avec(config.Agent{RacineProc: "/proc"}) {
		t.Error("clé absente : aucun relevé des voisins attendu")
	}
	if !avec(config.Agent{RacineProc: "/proc", IpamVoisins: true}) {
		t.Error("ipam_voisins vrai : relevé des voisins attendu")
	}
}
