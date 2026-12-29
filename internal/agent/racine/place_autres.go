// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux

package racine

import "time"

// lirePlace : Linux seulement (l'assistant root n'existe pas ailleurs).
func lirePlace(avant *Place, _ time.Time) *Place { return avant }
