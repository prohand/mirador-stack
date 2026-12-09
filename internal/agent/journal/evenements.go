// SPDX-License-Identifier: GPL-3.0-or-later

package journal

// Journaux d'événements Windows (SPEC § 168) : fonctions sans appel système,
// testées sous Linux comme sous Windows. La lecture elle-même est dans
// lecteur_windows.go.

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// CanauxWindows : journaux lus. « Security » est exclu : il demande des
// droits d'administrateur et produit un très gros volume.
var CanauxWindows = []string{"System", "Application"}

// prioriteWindows convertit un niveau Windows en priorité syslog (même
// étiquette « level » que sous Linux) : 1 critique → crit, 2 erreur → err,
// 3 avertissement → warning, 0 et 4 information → info, 5 détaillé → debug.
func prioriteWindows(niveau uint8) int {
	switch niveau {
	case 1:
		return 2
	case 2:
		return 3
	case 3:
		return 4
	case 5:
		return 7
	}
	return 6
}

// requeteDepuis : requête XPath des événements après le numéro dernier,
// sans le niveau « détaillé » (5) et sans ceux de plus de ageMaxMs
// (reprise après un long arrêt, même limite que journald : 12 h).
func requeteDepuis(dernier uint64, ageMaxMs int64) string {
	return fmt.Sprintf("*[System[(Level=0 or Level=1 or Level=2 or Level=3 or Level=4) and EventRecordID>%d and TimeCreated[timediff(@SystemTime)<=%d]]]",
		dernier, ageMaxMs)
}

// curseurEvenements : position par journal, écrite « System=123;Application=45 »
// (forme acceptée par curseurValide).
type curseurEvenements map[string]uint64

func (c curseurEvenements) String() string {
	var b strings.Builder
	for _, canal := range CanauxWindows {
		if n, ok := c[canal]; ok {
			if b.Len() > 0 {
				b.WriteByte(';')
			}
			b.WriteString(canal + "=" + strconv.FormatUint(n, 10))
		}
	}
	return b.String()
}

// lireCurseurEvenements : positions connues ; un morceau illisible ou un
// journal inconnu est ignoré (on repartira de la fin de ce journal).
func lireCurseurEvenements(brut string) curseurEvenements {
	c := curseurEvenements{}
	if !curseurValide(brut) {
		return c
	}
	for _, morceau := range strings.Split(brut, ";") {
		canal, n, ok := strings.Cut(morceau, "=")
		if !ok {
			continue
		}
		v, err := strconv.ParseUint(n, 10, 64)
		if err != nil {
			continue
		}
		for _, connu := range CanauxWindows {
			if canal == connu {
				c[canal] = v
			}
		}
	}
	return c
}

// tailleMaxMessage : un message plus long est coupé (protection mémoire).
const tailleMaxMessage = 16 << 10

// messageEvenement : texte envoyé, précédé du numéro d'événement (utile
// pour chercher « 7036 » ou « 1000 ») ; fins de ligne Windows ramenées à
// « \n », blancs de fin retirés, longueur bornée sans couper un caractère.
func messageEvenement(id uint16, texte string) string {
	texte = strings.TrimSpace(strings.ReplaceAll(texte, "\r\n", "\n"))
	if texte == "" {
		texte = "(pas de texte pour cet événement)"
	}
	m := "[" + strconv.Itoa(int(id)) + "] " + texte
	if len(m) > tailleMaxMessage {
		m = m[:tailleMaxMessage]
		for !utf8.ValidString(m) {
			m = m[:len(m)-1]
		}
	}
	return m
}
