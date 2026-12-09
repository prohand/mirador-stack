// SPDX-License-Identifier: GPL-3.0-or-later

package direct

import "os"

// proprietaire : inconnu sous Windows (pas de /proc).
func proprietaire(os.FileInfo) (uint32, bool) { return 0, false }
