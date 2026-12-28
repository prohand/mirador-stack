// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"os"
	"syscall"
)

// dateChangement : date écrite par le noyau à chaque changement du fichier ou
// de ses droits. Contrairement à la date de modification, « touch » ne sait
// pas la remettre.
func dateChangement(i os.FileInfo) int64 {
	if st, ok := i.Sys().(*syscall.Stat_t); ok {
		return st.Ctim.Nano()
	}
	return 0
}
