// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux

package racine

import "time"

// mesurerPlaces : Linux seulement (l'assistant root n'existe pas ailleurs).
func mesurerPlaces(*Resultat, time.Time, func() error) error { return nil }
