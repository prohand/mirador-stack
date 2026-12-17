// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"time"

	"mirador-stack/internal/agent/journal"
	"mirador-stack/internal/agent/metrics"
)

// Sauvegardes Windows (SPEC § 236, partie 5) : Windows Server Backup et
// Veeam Agent for Windows, lus dans leur journal d'événements. Elles
// deviennent des tâches « windows » (mêmes séries mirador_tache_* que les
// timers systemd), que le serveur range dans la page Sauvegardes.
//
// Numéros d'événements à confirmer sur une vraie machine (SPEC § 236.4) :
//   - Windows Server Backup (journal Microsoft-Windows-Backup) : 1 = début,
//     4 = fin réussie ; tout événement de niveau erreur ou critique du même
//     journal = échec (les numéros d'échec sont nombreux : 5, 9, 19, 49…) ;
//   - Veeam Agent (journal « Veeam Agent ») : 110 = début, 190 = fin ; le
//     niveau de l'événement 190 dit le résultat (erreur = échec,
//     avertissement ou information = réussie).
// Ce fichier-ci n'appelle pas le système : testé sous Linux.

// outilWindows : un outil de sauvegarde et ses événements.
type outilWindows struct {
	Nom          string   // nom de la tâche (« Windows Server Backup »)
	Canal        string   // journal d'événements
	Debut        []uint16 // événements de début
	Fin          []uint16 // événements de fin (résultat d'après le niveau)
	ErreurEstFin bool     // tout événement d'erreur du journal est une fin en échec
}

// OutilsWindows : outils lus.
var OutilsWindows = []outilWindows{
	{Nom: "Windows Server Backup", Canal: "Microsoft-Windows-Backup", Debut: []uint16{1}, Fin: []uint16{4}, ErreurEstFin: true},
	{Nom: "Veeam Agent", Canal: "Veeam Agent", Debut: []uint16{110}, Fin: []uint16{190}},
}

// requete : XPath des événements utiles de l'outil.
func (o outilWindows) requete() string {
	return journal.RequeteSauvegarde(append(append([]uint16{}, o.Debut...), o.Fin...), o.ErreurEstFin)
}

// etatSauvegarde : dernière exécution d'après les événements (dans
// n'importe quel ordre). vu faux : aucun événement utile.
type etatSauvegarde struct {
	Debut, Fin time.Time
	Code       int
	Vu         bool
}

func (o outilWindows) etat(evts []journal.EvenementCourt) etatSauvegarde {
	var e etatSauvegarde
	dans := func(id uint16, l []uint16) bool {
		for _, x := range l {
			if x == id {
				return true
			}
		}
		return false
	}
	for _, x := range evts {
		if x.Temps.IsZero() {
			continue
		}
		erreur := x.Niveau == 1 || x.Niveau == 2
		switch {
		case dans(x.ID, o.Debut):
			if x.Temps.After(e.Debut) {
				e.Debut, e.Vu = x.Temps, true
			}
		case dans(x.ID, o.Fin) || (o.ErreurEstFin && erreur):
			if x.Temps.After(e.Fin) {
				e.Fin, e.Vu = x.Temps, true
				e.Code = 0
				if erreur {
					e.Code = 1
				}
			}
		}
	}
	// Un début plus ancien qu'une exécution précédente ne sert pas : seule
	// la durée de la dernière exécution compte (début après la fin = en cours).
	return e
}

// ajouterSauvegardeWindows : séries de la tâche (source « windows »).
func ajouterSauvegardeWindows(b *metrics.Batch, nom string, e etatSauvegarde) {
	if !e.Vu {
		return
	}
	AjouterTache(b, "windows", nom, e.Debut, e.Fin, e.Code, time.Time{})
}
