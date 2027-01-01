// SPDX-License-Identifier: GPL-3.0-or-later

package console

import "slices"

// Page Machines simplifiée (SPEC § 265, demande du 21/12) : petites tuiles
// pour les machines sans mesures, deux pastilles au plus par tuile (les
// plus graves), colonne « Adresse utilisée » seulement si elle sert.

// SansMesures : ni CPU, ni mémoire, ni disque (équipement relevé par
// ping ou SNMP sans ressources, agent pas encore remonté…). Un collecteur
// garde sa grande tuile s'il relève des équipements : elle les montre.
func (t tuileMachine) SansMesures() bool {
	return t.NbEquipements == 0 && (t.M == nil || t.M.PctCPU < 0)
}

// separerPetites : tuiles avec mesures d'un côté, sans mesures de l'autre
// (affichées en petites tuiles sous les autres : avant, de grandes cartes
// presque vides, étirées à la hauteur de leurs voisines).
func separerPetites(ts []tuileMachine) (grandes, petites []tuileMachine) {
	for _, t := range ts {
		if t.SansMesures() {
			petites = append(petites, t)
		} else {
			grandes = append(grandes, t)
		}
	}
	return grandes, petites
}

// Colonnes : place prise par un bloc sur la page (SPEC § 593), en nombre de
// tuiles. Un petit site laisse la suite de la ligne au site suivant. 0 :
// toute la ligne (vue en liste, bloc replié, ou six tuiles et plus).
func (g groupeMachines) Colonnes() int {
	n := max(len(g.Tuiles), len(g.Petites))
	if g.Replie || n >= 6 {
		return 0
	}
	return n
}

// pastillesMax : pastilles montrées sur une tuile ; au-delà, « +N » qui
// s'ouvre sur les autres (pve1 en avait cinq, retour du 21/12).
const pastillesMax = 2

// Pastilles : problèmes de la machine, les rouges d'abord, puis les
// orange, chacun dans l'ordre d'avant. Les textes sont écrits par le
// morceau « pastille-tuile » (langue et durées de la page).
func (t tuileMachine) Pastilles() []string {
	var rouges, orange []string
	switch {
	case t.VuLe == 0:
		rouges = append(rouges, "jamais")
	case t.Muette:
		rouges = append(rouges, "muette")
	}
	if t.MajEchec != "" {
		rouges = append(rouges, "maj")
	}
	if m := t.M; m != nil {
		if m.Alertes > 0 && !m.Muette {
			if m.ClasseAlertes == "erreur" {
				rouges = append(rouges, "alertes")
			} else {
				orange = append(orange, "alertes")
			}
		}
		if m.PleinDans != "" {
			if m.PleinUrgent {
				rouges = append(rouges, "disque")
			} else {
				orange = append(orange, "disque")
			}
		}
		if m.PaquetsSecurite > 0 {
			orange = append(orange, "securite")
		}
		if m.Redemarrage {
			orange = append(orange, "redemarrer")
		}
	}
	if t.AValider > 0 {
		orange = append(orange, "valider")
	}
	if t.M != nil && t.M.Prises > 0 && !t.Muette {
		orange = append(orange, "prises") // grise, en dernier (SPEC § 459)
	}
	return append(rouges, orange...)
}

// Raisons : pastilles de la présentation « Tableau » ; « muette » et « mise à
// jour en échec » y ont déjà leur colonne (SPEC § 546 : avant, une alerte ou
// un disque bientôt plein n'y étaient écrits nulle part).
func (t tuileMachine) Raisons() []string {
	return slices.DeleteFunc(t.Pastilles(), func(k string) bool { return k == "jamais" || k == "muette" || k == "maj" })
}

// PastillesVues et PastillesCachees : les premières, et le reste (« +N »).
func (t tuileMachine) PastillesVues() []string {
	p := t.Pastilles()
	if len(p) > pastillesMax {
		return p[:pastillesMax]
	}
	return p
}

func (t tuileMachine) PastillesCachees() []string {
	p := t.Pastilles()
	if len(p) > pastillesMax {
		return p[pastillesMax:]
	}
	return nil
}
