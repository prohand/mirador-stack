// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux

package racine

import "os"

// dateChangement : les dossiers choisis ne sont suivis que sous Linux.
func dateChangement(os.FileInfo) int64 { return 0 }
