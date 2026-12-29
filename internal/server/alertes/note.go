// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"regexp"
	"strings"
)

// Notes des règles (SPEC § 535). Dans le code et dans les bases déjà en
// service, elles renvoient au cahier des charges (« SPEC § 45 ») ou à la date
// d'une demande : utile pour maintenir, sans intérêt à l'écran.

var (
	// « (SPEC § 45, § 245) », « (retour du 19/12, SPEC § 244) », « (revue du 28/11) ».
	renvoiEntreParentheses = regexp.MustCompile(` ?\((?:SPEC §|retour du |revue du |demande du )[^)]*\)`)
	// « SPEC § 4.6 bis », « SPEC § 410 et 426 », « Demande du 27/11 ».
	renvoiSeul = regexp.MustCompile(`^(?:SPEC § ?[0-9.]+(?: bis)?(?:(?: et |, )(?:§ ?)?[0-9.]+)*|Demande du \d{2}/\d{2})$`)
	// Les mêmes, suivis d'un texte : « SPEC § 167 : posée par défaut… ».
	renvoiAvant = regexp.MustCompile(`^(?:SPEC § ?[0-9.]+(?: bis)?(?:(?: et |, )(?:§ ?)?[0-9.]+)*|Demande du \d{2}/\d{2}) : `)
)

// NoteLisible : la note d'une règle sans ses renvois internes. Une note écrite
// par l'utilisateur, sans renvoi, ne change pas.
func NoteLisible(note string) string {
	if !strings.Contains(note, "SPEC §") && !strings.Contains(note, " du ") {
		return note
	}
	parts := strings.Split(note, " ; ")
	garde := parts[:0]
	for _, p := range parts {
		p = renvoiEntreParentheses.ReplaceAllString(p, "")
		p = renvoiAvant.ReplaceAllString(p, "")
		if !renvoiSeul.MatchString(p) {
			garde = append(garde, p)
		}
	}
	return strings.Join(garde, " ; ")
}
