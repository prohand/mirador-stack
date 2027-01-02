// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strings"

	"mirador-stack/internal/i18n"
)

// Page Sauvegardes simplifiée (demande du 21/12, SPEC § 263) : 4 tuiles au
// lieu de 7 et des onglets (Sauvegardes, Couverture, Copies par VM,
// Stockage, Réglages) avec un seul chiffre chacun, celui des problèmes,
// comme la fiche machine (SPEC § 261). Tout est compté sur les données déjà
// lues pour la page : aucune requête de plus.

// ongletsSauv : le chiffre de chaque onglet (Réglages n'en a pas).
type ongletsSauv struct {
	Sauvegardes, Couverture, Copies, Stockage, Essais, HorsSite pastilleOnglet
}

// tuilesSauvL : textes des tuiles et chiffres des onglets, dans la langue l.
func tuilesSauvL(d *vueSauvegardes, l i18n.Langue) {
	tf := func(n int, texte string) string { return i18n.Pluriel(l, float64(n), i18n.Tf(l, texte, n)) }
	o := &d.Onglets
	o.Sauvegardes.ajouter(d.NbEchec, true, tf(d.NbEchec, "%d en échec"))
	o.Sauvegardes.ajouter(d.NbRetard, true, tf(d.NbRetard, "%d en retard"))
	o.Sauvegardes.ajouter(d.NbAttention, false, tf(d.NbAttention, "%d inhabituelle(s)"))
	// Tuile « À regarder » : le même détail que la bulle de l'onglet.
	d.DetailRegarder = o.Sauvegardes.Titre
	nvm, nmach := len(d.SansSauvegarde), len(d.MachinesSans)
	o.Couverture.ajouter(nvm, false, tf(nvm, "%d VM sans sauvegarde planifiée"))
	o.Couverture.ajouter(nmach, false, tf(nmach, "%d machine(s) sans sauvegarde connue"))
	o.Couverture.ajouter(d.NbManuellesARefaire, false, tf(d.NbManuellesARefaire, "%d sauvegarde(s) manuelle(s) à refaire"))
	o.Essais.ajouter(d.NbEssaisAFaire, false, tf(d.NbEssaisAFaire, "%d essai(s) de restauration à faire"))
	o.HorsSite.ajouter(d.HorsSite.AVoir(), false, tf(d.HorsSite.AVoir(), "%d sans copie récente hors du site"))
	var parts []string
	if nvm > 0 {
		parts = append(parts, tf(nvm, "%d VM"))
	}
	if nmach > 0 {
		parts = append(parts, tf(nmach, "%d machine(s)"))
	}
	d.DetailSans = strings.Join(parts, " · ")
	o.Copies.ajouter(d.NbCopiesPb, true, tf(d.NbCopiesPb, "%d VM ou machine(s) à regarder"))
	var grave, att int
	for _, s := range d.Stockages {
		switch {
		case s.PleinBientot, s.Verif != nil && !s.Verif.Absent && !s.Verif.OK, s.GC != nil && !s.GC.Absent && !s.GC.OK, s.Elagage != nil && !s.Elagage.OK:
			grave++
		case s.GroupesEnRetard > 0, s.Verif != nil && (s.Verif.Absent || s.Verif.Ancien), s.GC != nil && (s.GC.Absent || s.GC.Ancien), s.Elagage != nil && s.Elagage.Ancien:
			att++
		}
	}
	o.Stockage.ajouter(grave, true, tf(grave, "%d stockage(s) en problème"))
	o.Stockage.ajouter(att, false, tf(att, "%d stockage(s) à regarder"))
}
