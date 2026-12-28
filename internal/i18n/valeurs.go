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

// valeurDeMessage : valeur trouvée dans une phrase traduite par un modèle.
// Elle peut être un texte libre (nom, liste de ports « 80,443 », machine
// appelée « mars ») : seule une valeur qui est en entier un nombre avec son
// unité, une durée ou une date est écrite à l'anglaise. apres : ce qui la suit
// dans la phrase (« 0,75 » puis « % » est un nombre à virgule).
func valeurDeMessage(v, apres string) string {
	switch {
	case !reMesure.MatchString(v) && !reDate.MatchString(v):
		return v
	case reListe.MatchString(v) && !reUniteSuit.MatchString(apres):
		return v
	}
	return Valeur(EN, v)
}

const (
	unNombre = `\d+(?:[\x{202f}\x{a0}]\d{3})*(?:,\d+)?`
	uneUnite = `(?:[KMGT]i?(?:o|bit)(?:/s)?|octets?(?:/s)?|bit/s|j|ans?|sem\.|h|min|s|ms|µs|%|°C|[kMGT])`
	uneDate  = `(?:janvier|février|mars|avril|mai|juin|juillet|août|septembre|octobre|novembre|décembre)`
)

var (
	// « 4 j 2 h », « 2 h 05 », « 20,5 Go », « ~3,2 Go / 10 Go », « il y a 3 min ».
	reMesure = regexp.MustCompile(`^(?:(?:il y a |dans )?[-+~<>≥≤≈]? ?` + unNombre + `(?:[ \x{202f}\x{a0}]?` + uneUnite + `)?(?:(?: | ?[/→×–] ?)` + unNombre + `(?:[ \x{202f}\x{a0}]?` + uneUnite + `)?)*|jamais|à l'instant)$`)
	// « 12 mars », « mars 2026 », « 12 mars 2026 08:30 », « hier 23:52 » ; un
	// mois seul peut être un nom.
	reDate = regexp.MustCompile(`^(?:\d{1,2} ` + uneDate + `(?: \d{4})?|` + uneDate + ` \d{4}|aujourd'hui|hier|demain)(?: \d{1,2}:\d{2})?$`)
	// « 80,443 » : deux ports, pas un nombre à virgule (« 0,5 » en est un).
	reListe     = regexp.MustCompile(`^\d+,\d{2,}$`)
	reUniteSuit = regexp.MustCompile(`^[ \x{202f}\x{a0}]?` + uneUnite + `(?:[^\pL\pN]|$)`)
)

var remplacerDebut = strings.NewReplacer("aujourd'hui ", "today ", "demain ", "tomorrow ", "hier ", "yesterday ")

var (
	reMilliers = regexp.MustCompile(`(\d)[\x{202f}\x{a0}](\d{3})`)
	reDecimale = regexp.MustCompile(`(\d),(\d)`)
	reUnite    = regexp.MustCompile(`(\d)( ?)(Gio|Mio|Kio|Tio|Pio|Go|Mo|Ko|ko|To|Po|octets|octet|o|j|ans|an|sem\.)(/s)?\b`)
	unites     = map[string]string{"Gio": "GiB", "Mio": "MiB", "Kio": "KiB", "Tio": "TiB", "Pio": "PiB", "Go": "GB", "Mo": "MB",
		"Ko": "kB", "ko": "kB", "To": "TB", "Po": "PB", "o": "B", "octets": "bytes", "octet": "byte", "j": "d", "ans": "years", "an": "year", "sem.": "wk"}
	mois = map[string]string{"janvier": "January", "février": "February", "mars": "March", "avril": "April",
		"mai": "May", "juin": "June", "juillet": "July", "août": "August", "septembre": "September",
		"octobre": "October", "novembre": "November", "décembre": "December"}
	reMois = regexp.MustCompile(`\b(janvier|février|mars|avril|mai|juin|juillet|août|septembre|octobre|novembre|décembre)\b`)
)
