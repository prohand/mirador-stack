// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"slices"
	"strings"
	"testing"

	"mirador-stack/internal/server/flotte"
)

// Page Machines simplifiée (SPEC § 265) : pastilles triées et limitées,
// petites tuiles pour les machines sans mesures.
func TestPastillesTuile(t *testing.T) {
	m := &ligneParc{PctCPU: 30, Alertes: 3, ClasseAlertes: "erreur", PaquetsSecurite: 1, Redemarrage: true}
	tu := tuileMachine{vueMachine: vueMachine{InfoMachine: flotte.InfoMachine{Nom: "pve1", VuLe: 1, MajEchec: "signature refusée"}, AValider: 6}, M: m}
	if got := tu.Pastilles(); !slices.Equal(got, []string{"maj", "alertes", "securite", "redemarrer", "valider"}) {
		t.Errorf("ordre : %v", got)
	}
	if v, c := tu.PastillesVues(), tu.PastillesCachees(); len(v) != 2 || len(c) != 3 {
		t.Errorf("deux montrées, trois derrière « +3 » : %v / %v", v, c)
	}
	// Alertes orange après une mise à jour en attente rouge ; muette avant tout.
	m2 := &ligneParc{PctCPU: 10, Alertes: 1, ClasseAlertes: "attention", PleinDans: "plein dans 3 j", PleinUrgent: true}
	tu2 := tuileMachine{vueMachine: vueMachine{InfoMachine: flotte.InfoMachine{Nom: "nas", VuLe: 1}, Muette: true}, M: m2}
	if got := tu2.Pastilles(); !slices.Equal(got, []string{"muette", "disque", "alertes"}) {
		t.Errorf("muette d'abord, puis le rouge, puis l'orange : %v", got)
	}
	if !slices.Equal(tu2.PastillesCachees(), []string{"alertes"}) || len((tuileMachine{vueMachine: vueMachine{InfoMachine: flotte.InfoMachine{VuLe: 1}}}).Pastilles()) != 0 {
		t.Error("trois pastilles : une derrière « +1 » ; machine sans problème : aucune")
	}
}

func TestSeparerPetites(t *testing.T) {
	ts := []tuileMachine{
		{vueMachine: vueMachine{InfoMachine: flotte.InfoMachine{Nom: "coll", Type: "collecteur"}}, NbEquipements: 2},
		{vueMachine: vueMachine{InfoMachine: flotte.InfoMachine{Nom: "coll2", Type: "collecteur"}}},
		{vueMachine: vueMachine{InfoMachine: flotte.InfoMachine{Nom: "dhcp1"}, ReleveePar: "coll"}},
		{vueMachine: vueMachine{InfoMachine: flotte.InfoMachine{Nom: "fw"}, ReleveePar: "coll"}, M: &ligneParc{PctCPU: 12}},
		{vueMachine: vueMachine{InfoMachine: flotte.InfoMachine{Nom: "portable"}}, M: &ligneParc{PctCPU: -1}},
	}
	g, p := separerPetites(ts)
	noms := func(l []tuileMachine) string {
		var n []string
		for _, x := range l {
			n = append(n, x.Nom)
		}
		return strings.Join(n, ",")
	}
	if noms(g) != "coll,fw" || noms(p) != "coll2,dhcp1,portable" {
		t.Errorf("grandes %q, petites %q", noms(g), noms(p))
	}
}
