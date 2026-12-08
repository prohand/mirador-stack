// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"html/template"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
)

// fonctions : fonctions des gabarits dans une langue (SPEC § 159).
//
// Dans les gabarits :
//   - {{t "Texte en français"}} : texte traduit (le français sert de clé) ;
//   - {{tf "%d machine(s) muette(s)" .N}} : avec des valeurs, accordé ;
//   - {{t .Titre}} : texte venu du code (traduit s'il est au catalogue) ;
//   - {{langue}} : « fr » ou « en » (attribut lang de la page).
//
// En anglais, les fonctions de mise en forme (durées, tailles, nombres,
// dates relatives) écrivent à l'anglaise (i18n.Valeur).
func fonctions(l i18n.Langue) template.FuncMap {
	f := fonctionsFR()
	f["langue"] = func() string { return string(l) }
	f["t"] = func(s string) string { return i18n.Message(l, s) }
	f["tf"] = func(format string, args ...any) string {
		return accorderTexteL(l, i18n.Tf(l, format, args...))
	}
	f["accord"] = func(n any, texte string) string {
		if l != i18n.EN {
			return accorder(n, texte)
		}
		v, _ := strconv.ParseFloat(fmt.Sprint(n), 64)
		return i18n.Pluriel(l, v, i18n.T(l, texte))
	}
	if l == i18n.FR {
		return f
	}
	v := func(s string) string { return i18n.Valeur(l, s) }
	// Fonctions qui rendent une valeur mise en forme : même calcul, écrit à
	// l'anglaise.
	for _, nom := range []string{"dateS", "dateMs", "date", "heure", "heureLog", "depuisS", "depuisMs", "duree",
		"dureeVM", "taille", "tailleOctets", "pct", "nombre", "enGo", "moisAnnee", "periodeFr", "dureeFr", "secondes",
		"minutes", "heures", "mio", "entier"} {
		ancienne, ok := f[nom]
		if !ok {
			continue
		}
		switch fn := ancienne.(type) {
		case func(int64) string:
			f[nom] = func(x int64) string { return v(fn(x)) }
		case func(time.Time) string:
			f[nom] = func(x time.Time) string { return v(fn(x)) }
		case func(time.Duration) string:
			f[nom] = func(x time.Duration) string { return v(fn(x)) }
		case func(float64) string:
			f[nom] = func(x float64) string { return v(fn(x)) }
		case func(int) string:
			f[nom] = func(x int) string { return v(fn(x)) }
		case func(string) string:
			f[nom] = func(x string) string { return v(fn(x)) }
		case func(any) string:
			f[nom] = func(x any) string { return v(fn(x)) }
		}
	}
	f["dureeC"] = func(x any) string { return v(dureeCourte(x)) }
	f["sansIlYA"] = func(s string) string {
		return strings.TrimSuffix(strings.TrimPrefix(s, "il y a "), " ago")
	}
	return f
}
