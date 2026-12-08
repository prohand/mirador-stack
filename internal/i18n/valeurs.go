// SPDX-License-Identifier: GPL-3.0-or-later

package i18n

import (
	"regexp"
	"strings"
)

// Valeur : une valeur mise en forme à la française (durée, taille, nombre,
// date relative) écrite à l'anglaise. Ne s'applique qu'aux sorties des
// fonctions de mise en forme (jamais à un texte libre) : « il y a 3 min » →
// « 3 min ago », « 20,5 Go » → « 20.5 GB », « 38 214 » → « 38,214 »,
// « 7 j » → « 7 d », « décembre 2026 » → « December 2026 ».
func Valeur(l Langue, s string) string {
	if l != EN || s == "" {
		return s
	}
	switch s {
	case "jamais":
		return "never"
	case "à l'instant":
		return "just now"
	case "aucun", "aucune":
		return "none"
	}
	if r, ok := strings.CutPrefix(s, "il y a "); ok {
		return Valeur(l, r) + " ago"
	}
	if r, ok := strings.CutPrefix(s, "dans "); ok {
		return "in " + Valeur(l, r)
	}
	s = remplacerDebut.Replace(s)
	// Virgule décimale → point, puis espace des milliers → virgule (dans
	// cet ordre : la virgule des milliers ne doit pas devenir un point).
	s = reDecimale.ReplaceAllString(s, "$1.$2")
	s = reMilliers.ReplaceAllString(s, "$1,$2")
	s = reMilliers.ReplaceAllString(s, "$1,$2") // 1 234 567 : deux passes
	s = reUnite.ReplaceAllStringFunc(s, func(m string) string {
		p := reUnite.FindStringSubmatch(m)
		return p[1] + p[2] + unites[p[3]] + p[4]
	})
	s = reMois.ReplaceAllStringFunc(s, func(m string) string { return mois[m] })
	return s
}

var remplacerDebut = strings.NewReplacer("aujourd'hui ", "today ", "demain ", "tomorrow ", "hier ", "yesterday ")

var (
	reMilliers = regexp.MustCompile(`(\d)[\x{202f}\x{a0}](\d{3})`)
	reDecimale = regexp.MustCompile(`(\d),(\d)`)
	reUnite    = regexp.MustCompile(`(\d)( ?)(Gio|Mio|Kio|Tio|Go|Mo|Ko|To|octets|octet|j|ans|an|sem\.)(/s)?\b`)
	unites     = map[string]string{"Gio": "GiB", "Mio": "MiB", "Kio": "KiB", "Tio": "TiB", "Go": "GB", "Mo": "MB",
		"Ko": "kB", "To": "TB", "octets": "bytes", "octet": "byte", "j": "d", "ans": "years", "an": "year", "sem.": "wk"}
	mois = map[string]string{"janvier": "January", "février": "February", "mars": "March", "avril": "April",
		"mai": "May", "juin": "June", "juillet": "July", "août": "August", "septembre": "September",
		"octobre": "October", "novembre": "November", "décembre": "December"}
	reMois = regexp.MustCompile(`\b(janvier|février|mars|avril|mai|juin|juillet|août|septembre|octobre|novembre|décembre)\b`)
)
