// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"time"

	"mirador-stack/internal/server/modeles"
)

// Règle remplacée par un modèle (SPEC § 24.2 et 565) : sur les machines qui
// portent le modèle, le moteur fait taire la règle fournie ou importée et
// c'est celle du modèle qui sonne. La page Règles le dit, sinon deux règles
// du même nom ont l'air de faire double emploi.

// regleRemplacee : ce qui remplace une règle, et où.
type regleRemplacee struct {
	Modeles  []*modeles.Modele // modèles portés par au moins une machine
	Machines int
}

// Lien : page du modèle.
func (regleRemplacee) Lien(m *modeles.Modele) string { return lienModele(m) }

// reglesRemplacees : par nom de règle. Lu dans les séries dont le moteur se
// sert lui-même pour faire taire la règle (écrites chaque minute) : deux
// lectures, quel que soit le nombre de machines. Rien si elles manquent.
func (c *Console) reglesRemplacees(ctx context.Context, t time.Time) map[string]regleRemplacee {
	par := modeles.Remplacees()
	if c.lecteur == nil || len(par) == 0 {
		return nil
	}
	ech, err := c.instant(ctx, `count by (regle) (mirador_machine_regle_remplacee)`, t)
	if err != nil || len(ech) == 0 {
		return nil
	}
	portes, err := c.instant(ctx, `count by (modele) (mirador_machine_modele)`, t)
	if err != nil {
		return nil
	}
	porte := map[string]bool{}
	for _, e := range portes {
		porte[e.Etiquettes.Get("modele")] = true
	}
	out := map[string]regleRemplacee{}
	for _, e := range ech {
		nom := e.Etiquettes.Get("regle")
		r := regleRemplacee{Machines: int(e.Valeur)}
		for _, n := range par[nom] {
			if m := modeles.Trouver(n); m != nil && porte[n] {
				r.Modeles = append(r.Modeles, m)
			}
		}
		if len(r.Modeles) > 0 && r.Machines > 0 {
			out[nom] = r
		}
	}
	return out
}
