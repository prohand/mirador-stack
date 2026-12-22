// SPDX-License-Identifier: GPL-3.0-or-later

// Package durees écrit les durées, d'une seule façon dans tout mirador
// (SPEC § 286) : nombre, espace, unité (ms, s, min, h, j), minutes sur deux
// chiffres après les heures (« 2 h 05 »). Le script du navigateur fait
// pareil (console/statique/js/01-base.js et graphes.js).
//
// Le texte est en français ; i18n.Valeur l'écrit à l'anglaise (« 3 d »).
package durees

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

const jour = 24 * time.Hour

// Texte : l'essentiel, pour un âge ou une liste : « 40 s », « 12 min »,
// « 2 h 05 », « 47 h 10 », puis « 3 j » à partir de deux jours.
func Texte(d time.Duration) string {
	switch {
	case d < 0:
		return moins(d, Texte)
	case d < time.Minute:
		return entier(d/time.Second, "s")
	case d < time.Hour:
		return entier(d/time.Minute, "min")
	case d < 2*jour:
		return heures(d)
	}
	return entier(d/jour, "j")
}

// Precise : une unité de plus que Texte, quand le détail compte (durée d'une
// alerte, d'un arrêt, compte à rebours) : « 3 min 05 s », « 2 h 05 »,
// « 4 j 2 h ».
func Precise(d time.Duration) string {
	switch {
	case d < 0:
		return moins(d, Precise)
	case d >= time.Minute && d < time.Hour:
		if s := d % time.Minute / time.Second; s > 0 {
			return fmt.Sprintf("%d min %02d s", d/time.Minute, s)
		}
	case d >= 2*jour:
		if h := d % jour / time.Hour; h > 0 {
			return fmt.Sprintf("%d j %d h", d/jour, h)
		}
	}
	return Texte(d)
}

// Mesure : durée mesurée, en secondes (temps de réponse, écart d'horloge) :
// « 0,4 ms », « 45 ms », « 1,2 s », puis comme Precise.
func Mesure(s float64) string {
	switch {
	case math.IsNaN(s) || math.IsInf(s, 0):
		return strconv.FormatFloat(s, 'g', -1, 64)
	case s < 0:
		return "-" + Mesure(-s)
	case s == 0:
		return "0 s"
	case s < 0.00995:
		return dixieme(s*1000) + " ms"
	case s < 0.9995:
		return strconv.FormatFloat(s*1000, 'f', 0, 64) + " ms"
	case s < 9.95:
		return dixieme(s) + " s"
	case s > 9e9: // au-delà de 292 ans, time.Duration déborde
		return strconv.FormatFloat(s/86400, 'f', 0, 64) + " j"
	}
	return Precise(time.Duration(s * float64(time.Second)).Round(time.Second))
}

// dixieme : « 1,2 », « 3 » (pas de « 3,0 »).
func dixieme(v float64) string {
	return strings.Replace(strings.TrimSuffix(strconv.FormatFloat(v, 'f', 1, 64), ".0"), ".", ",", 1)
}

func heures(d time.Duration) string {
	if m := d % time.Hour / time.Minute; m > 0 {
		return fmt.Sprintf("%d h %02d", d/time.Hour, m)
	}
	return entier(d/time.Hour, "h")
}

func entier(n time.Duration, unite string) string {
	return strconv.FormatInt(int64(n), 10) + " " + unite
}

// moins : durée négative (échéance dépassée, horloge en avance). La plus
// petite valeur possible n'a pas d'opposé : prise à une nanoseconde près.
func moins(d time.Duration, f func(time.Duration) string) string {
	if d == math.MinInt64 {
		d++
	}
	return "-" + f(-d)
}
