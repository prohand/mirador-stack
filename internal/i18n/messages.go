// SPDX-License-Identifier: GPL-3.0-or-later

package i18n

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Message : texte venu du code (message de retour, erreur, libellé calculé)
// dans la langue demandée. D'abord la traduction exacte ; sinon, un modèle
// du catalogue avec des valeurs (« %d règle(s) importée(s) », « fuseau %q
// inconnu ») : les valeurs sont reprises telles quelles dans la phrase
// anglaise. Rien ne correspond : le texte reste en français.
//
// Coût : les modèles (clés qui contiennent un %) sont compilés une fois,
// rangés par leurs deux premières lettres ; un message n'en essaie que
// quelques-uns.
func Message(l Langue, s string) string {
	return message(l, s, 0)
}

// message : profondeur limitée (une valeur d'un modèle peut être elle-même
// un message connu : « sauvegarde : %w » → l'erreur qui suit est traduite
// aussi).
func message(l Langue, s string, profondeur int) string {
	if l != EN || s == "" {
		return s
	}
	if v, ok := catalogue()[s]; ok {
		return v
	}
	ms := modelesCompiles()
	if profondeur > 2 {
		return s
	}
	for _, m := range ms.par[debut(s)] {
		if v, ok := m.appliquer(s, profondeur); ok {
			return v
		}
	}
	for _, m := range ms.autres {
		if v, ok := m.appliquer(s, profondeur); ok {
			return v
		}
	}
	return s
}

type modele struct {
	fr    string // clé française (ordre des essais)
	fixe  int    // longueur du texte fixe : le modèle le plus précis d'abord
	re    *regexp.Regexp
	types []byte // verbe de chaque valeur : d, f ou s
	en    string
}

type modeles struct {
	par    map[string][]modele
	autres []modele // clés qui commencent par une valeur
}

var (
	unModele   sync.Once
	lesModeles modeles
)

// reVerbe : %d, %s, %q, %v, %.1f, %5.2f, %x… (pas %%). Pas de drapeau
// « espace » : « 90 % des » est du texte, pas un verbe.
var reVerbe = regexp.MustCompile(`%(?:\[\d+\])?[-+#0]*\d*(?:\.\d+)?[dsqvfgxXcw]`)

func modelesCompiles() modeles {
	unModele.Do(func() {
		lesModeles.par = map[string][]modele{}
		for fr, en := range catalogue() {
			if !strings.Contains(fr, "%") || strings.Count(fr, "%") == 2*strings.Count(fr, "%%") {
				continue
			}
			m, ok := compiler(fr, en)
			if !ok {
				continue
			}
			if d := debut(fr); d != "" && !strings.HasPrefix(fr, "%") {
				lesModeles.par[d] = append(lesModeles.par[d], m)
			} else {
				lesModeles.autres = append(lesModeles.autres, m)
			}
		}
		// Ordre fixe : le modèle qui a le plus de texte fixe passe avant
		// (« Sonde %s injoignable depuis %s » avant « Sonde %s ») ; à
		// égalité, l'ordre des clés. Sans cela, l'ordre d'une table Go
		// changerait la traduction d'un démarrage à l'autre.
		trier := func(ms []modele) {
			sort.Slice(ms, func(i, j int) bool {
				if ms[i].fixe != ms[j].fixe {
					return ms[i].fixe > ms[j].fixe
				}
				return ms[i].fr < ms[j].fr
			})
		}
		for _, ms := range lesModeles.par {
			trier(ms)
		}
		trier(lesModeles.autres)
	})
	return lesModeles
}

// compiler : « %d règle(s) » → ^(-?\d+) règle\(s\)$.
func compiler(fr, en string) (modele, bool) {
	var b strings.Builder
	b.WriteString("^")
	var types []byte
	reste := fr
	for {
		loc := reVerbe.FindStringIndex(reste)
		if loc == nil {
			b.WriteString(regexp.QuoteMeta(strings.ReplaceAll(reste, "%%", "%")))
			break
		}
		b.WriteString(regexp.QuoteMeta(strings.ReplaceAll(reste[:loc[0]], "%%", "%")))
		verbe := reste[loc[1]-1]
		switch verbe {
		case 'd', 'x', 'X':
			b.WriteString(`(-?[0-9a-fA-F]+)`)
			types = append(types, 'd')
		case 'f', 'g':
			b.WriteString(`(-?[0-9]+(?:[.,][0-9]+)?)`)
			types = append(types, 'f')
		default:
			b.WriteString(`(.+?)`)
			types = append(types, 's')
		}
		reste = reste[loc[1]:]
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	if err != nil {
		return modele{}, false
	}
	fixe := len(reVerbe.ReplaceAllString(fr, ""))
	return modele{fr: fr, fixe: fixe, re: re, types: types, en: en}, true
}

// appliquer : valeurs du texte français remises dans la phrase anglaise.
// Les valeurs sont données comme du texte (déjà mises en forme), les %d et
// %f de la phrase anglaise deviennent donc %s.
func (m modele) appliquer(s string, profondeur int) (string, bool) {
	p := m.re.FindStringSubmatch(s)
	if p == nil {
		return "", false
	}
	args := make([]any, 0, len(p)-1)
	for _, v := range p[1:] {
		if strings.HasPrefix(v, "\"") {
			if u, err := strconv.Unquote(v); err == nil {
				args = append(args, u)
				continue
			}
		}
		if m.types[len(args)] == 's' {
			v = message(EN, v, profondeur+1)
		}
		args = append(args, v)
	}
	en := reVerbe.ReplaceAllStringFunc(m.en, func(v string) string {
		if strings.HasSuffix(v, "q") {
			return v // %q : remis entre guillemets
		}
		if strings.HasPrefix(v, "%[") {
			return v[:strings.Index(v, "]")+1] + "s"
		}
		return "%s"
	})
	return Valeur(EN, fmt.Sprintf(en, args...)), true
}

// debut : deux premières lettres (clé de rangement des modèles).
func debut(s string) string {
	r := []rune(s)
	if len(r) < 2 {
		return string(r)
	}
	return string(r[:2])
}
