// SPDX-License-Identifier: GPL-3.0-or-later

package journal

// Écriture de la position de lecture sur disque, commune aux lecteurs
// Linux (journald), FreeBSD (fichier de syslog) et Windows (journaux
// d'événements). Sans étiquette de compilation : testée sous Linux.

import "mirador-stack/internal/atomique"

// ecrireCurseur écrit la position c dans chemin d'un seul coup
// (atomique.Ecrire : fichier temporaire unique, fsync, renommage, fsync du
// dossier) : après une coupure, on trouve l'ancienne position ou la
// nouvelle, jamais un fichier vide.
//
// Revue du 16/12, SPEC § 230.3 : l'appelant ne retient la position comme
// « écrite » qu'après le renommage réussi. Avant, elle l'était AVANT
// l'écriture : après un échec (disque plein, dossier absent), la même
// position n'était plus jamais réessayée, même à l'arrêt de l'agent.
func ecrireCurseur(chemin, c string) error {
	return atomique.Ecrire(chemin, []byte(c+"\n"), 0o600)
}
