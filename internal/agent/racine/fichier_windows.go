// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import "os"

// drapeauxSansLien : sous Windows, lecture seule (pas d'assistant root).
const drapeauxSansLien = os.O_RDONLY

// inode : inconnu sous Windows.
func inode(os.FileInfo) uint64 { return 0 }

// aRoot : jamais sous Windows (aucun programme n'est lancé).
func aRoot(os.FileInfo) bool { return false }
