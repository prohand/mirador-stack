// SPDX-License-Identifier: GPL-3.0-or-later

//go:build unix && !linux

package racine

import (
	"errors"
	"os"
)

// ouvrirSur : sans /proc/self/fd ni O_PATH (FreeBSD…), l'ouverture sûre de
// ouvrir.go n'est pas possible : refus. L'assistant root n'est installé
// que sous Linux (SPEC § 175).
func ouvrirSur(string, bool, func(string) bool) (*os.File, error) {
	return nil, errors.New("assistant root : Linux seulement")
}
