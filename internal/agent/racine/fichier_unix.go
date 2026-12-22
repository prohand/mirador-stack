// SPDX-License-Identifier: GPL-3.0-or-later

//go:build unix

package racine

import (
	"os"
	"syscall"
)

// drapeauxSansLien : lecture seule, sans suivre de lien final, sans bloquer
// (tube nommé) ni prendre de terminal.
const drapeauxSansLien = os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK | syscall.O_NOCTTY

// idFichier : système de fichiers et inode ; ensemble, un seul fichier.
type idFichier struct{ fs, inode uint64 }

// identite du fichier (vide si inconnue).
func identite(info os.FileInfo) idFichier {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return idFichier{uint64(st.Dev), st.Ino} // #nosec G115 -- simple identifiant
	}
	return idFichier{}
}

// aRoot : le fichier appartient à root.
func aRoot(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == 0
}
