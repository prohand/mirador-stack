// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"errors"
	"os"
)

// ouvrirSur : l'assistant root n'existe pas sous Windows (SPEC § 168) ;
// rien n'est ouvert.
func ouvrirSur(string, bool, func(string) bool) (*os.File, error) {
	return nil, errors.New("assistant root : non disponible sous Windows")
}
