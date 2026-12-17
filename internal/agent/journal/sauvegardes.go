// SPDX-License-Identifier: GPL-3.0-or-later

package journal

import (
	"strconv"
	"strings"
	"time"
)

// Sauvegardes Windows (SPEC § 236) : Windows Server Backup et Veeam Agent
// écrivent le début et la fin de chaque sauvegarde dans leur propre journal
// d'événements. L'agent y lit seulement les derniers événements utiles
// (DerniersEvenements, sous Windows), sans rien changer ni envoyer de logs.
// Ces fonctions-ci n'appellent pas le système : testées sous Linux.

// EvenementCourt : ce qui est gardé d'un événement.
type EvenementCourt struct {
	ID     uint16
	Niveau uint8 // 1 critique, 2 erreur, 3 avertissement, 4 information (0 : information)
	Temps  time.Time
}

// RequeteSauvegarde : requête XPath des événements dont le numéro est dans
// ids, ou (erreurs vrai) de niveau critique ou erreur.
func RequeteSauvegarde(ids []uint16, erreurs bool) string {
	var c []string
	for _, id := range ids {
		c = append(c, "EventID="+strconv.Itoa(int(id)))
	}
	if erreurs {
		c = append(c, "Level=1", "Level=2")
	}
	if len(c) == 0 {
		return "*"
	}
	return "*[System[(" + strings.Join(c, " or ") + ")]]"
}
