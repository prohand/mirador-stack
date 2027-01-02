// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"time"

	"mirador-stack/internal/server/taches"
)

// Page « Ajouter une tâche » (SPEC § 266) : même plan que « Ajouter une
// machine » et « Ajouter une sonde » : étapes en haut, « 1. Quoi ? » en
// cartes (tâche détectée à suivre, ou signal par curl), « 2. » le choix ou
// les réglages, « 3. Adresse à coller » une fois le signal créé.

type donneesAjoutTache struct {
	donneesTaches
	Quoi   string       // detectee, curl
	Saisie taches.Tache // réglages du signal (par défaut, ou gardés après un refus)
}

// pageAjoutTache : quoi vide → « Détectée sur une machine » s'il y en a à
// suivre, sinon « Signal par curl ». saisie : formulaire refusé à
// réafficher ; nouveau : signal tout juste créé (étape 3).
func (c *Console) pageAjoutTache(q *req, quoi string, saisie *taches.Tache, nouveau *nouveauPing) {
	d := donneesAjoutTache{donneesTaches: c.donneesTaches(q, ""), Saisie: taches.Tache{Source: taches.SourcePing, Periode: 24 * time.Hour, Marge: time.Hour, Gravite: "warning"}}
	d.Nouveau = nouveau
	if saisie != nil {
		d.Saisie = *saisie
	}
	switch {
	case quoi == "detectee" || quoi == "curl":
		d.Quoi = quoi
	case len(d.Detectees) > 0:
		d.Quoi = "detectee"
	default:
		d.Quoi = "curl"
	}
	d.couperDetectees(q)
	c.rendre(q, "taches-ajouter", "Ajouter une tâche", "taches", d)
}
