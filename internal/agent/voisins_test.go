// SPDX-License-Identifier: GPL-3.0-or-later

package agent

import (
	"testing"
	"time"
)

// Voisins ARP / NDP (SPEC § 163) : clé absente = rien lu ni envoyé ; clé
// vraie = séries mirador_voisin_info (le vrai /proc de la machine de test).
func TestVoisinsSelonCle(t *testing.T) {
	compter := func(voisins bool) (collecteur bool, series int) {
		cfg := cfgTest("http://127.0.0.1:1")
		cfg.IpamVoisins = voisins
		for _, c := range Collecteurs(cfg, journalMuet()) {
			collecteur = collecteur || c.Nom() == "voisins"
		}
		a := Nouveau(cfg, "", journalMuet())
		for _, s := range a.Remplir(time.Now(), true).Samples {
			if s.Name == "mirador_voisin_info" {
				series++
			}
		}
		return collecteur, series
	}
	if c, n := compter(false); c || n != 0 {
		t.Errorf("clé absente : collecteur %v, %d séries", c, n)
	}
	if c, _ := compter(true); !c {
		t.Error("ipam_voisins vrai : collecteur des voisins attendu")
	}
}
