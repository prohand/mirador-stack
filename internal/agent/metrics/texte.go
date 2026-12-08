// SPDX-License-Identifier: GPL-3.0-or-later

package metrics

import (
	"strings"
	"unicode/utf8"
)

// Propre : texte reçu d'un équipement, prêt pour une valeur d'étiquette :
// espaces du bord retirés, UTF-8 valide, sans caractère de contrôle, coupé
// à max octets au plus sans couper un caractère (UniFi, Leazone).
func Propre(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == utf8.RuneError {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	for len(s) > max {
		_, n := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-n]
	}
	return s
}
