// SPDX-License-Identifier: GPL-3.0-or-later

//go:build unix

package direct

import (
	"os"
	"syscall"
)

// proprietaire : identifiant du compte propriétaire du fichier.
func proprietaire(info os.FileInfo) (uint32, bool) {
	if s, ok := info.Sys().(*syscall.Stat_t); ok {
		return s.Uid, true
	}
	return 0, false
}
