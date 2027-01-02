// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"regexp"
	"strings"
	"testing"
)

// Avec plusieurs machines ou conteneurs affichés, chaque courbe doit dire de
// qui elle parle (SPEC § 621) : « limite » cinq fois de suite, ou « sda » sans
// la machine, ne sert à rien. Une requête qui réunit tout (max, sum, avg) n'a
// qu'une courbe ; une requête qui range par invité a déjà son nom.
func TestLegendesDisentDeQui(t *testing.T) {
	reuni := regexp.MustCompile(`^(100 \* )?-?(max|min|sum|avg|topk|bottomk)\b`)
	qui := regexp.MustCompile(`\{\{(instance|node|host|nas|onduleur|name|ap_name|essid)\}\}`)
	vues := 0
	for _, tb := range tableauxDepart {
		for _, r := range tb.Rangees {
			for _, p := range r.Panneaux {
				if p.Type != "courbe" {
					continue
				}
				for _, q := range p.Requetes {
					vues++
					if !qui.MatchString(q.Legende) && !reuni.MatchString(strings.TrimSpace(q.Expr)) {
						t.Errorf("%s, « %s » : la légende « %s » ne dit pas de qui il s'agit", tb.Titre, p.Titre, q.Legende)
					}
				}
			}
		}
	}
	if vues < 50 {
		t.Errorf("%d requêtes lues, bien plus attendues", vues)
	}
}
