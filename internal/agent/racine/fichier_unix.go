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

// inode du fichier (0 si inconnu).
func inode(info os.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return st.Ino
	}
	return 0
}

// aRoot : le fichier appartient à root.
func aRoot(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == 0
}
