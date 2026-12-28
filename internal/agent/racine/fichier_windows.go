// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import "os"

// drapeauxSansLien : sous Windows, lecture seule (pas d'assistant root).
const drapeauxSansLien = os.O_RDONLY

// idFichier : système de fichiers et inode.
type idFichier struct{ fs, inode uint64 }

// identite : inconnue sous Windows.
func identite(os.FileInfo) idFichier { return idFichier{} }

// aRoot : jamais sous Windows (aucun programme n'est lancé).
func aRoot(os.FileInfo) bool { return false }

// proprietaire : inconnu sous Windows.
func proprietaire(os.FileInfo) (uint32, bool) { return 0, false }
