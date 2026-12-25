// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"mirador-stack/internal/server/motifs"
)

// Champ « Exclure » de la page Logs (SPEC § 341) : les lignes qui contiennent
// l'un de ces mots, ou l'un de ces "textes exacts", ne sont pas montrées.
// Dans un texte, « * » remplace n'importe quoi (nombre, adresse, nom…).

// exclusionTexte : un mot entier, ou un texte.
type exclusionTexte struct {
	Texte string
	Mot   bool
}

func lettreOuChiffre(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// lireExclusions : le champ tel que tapé. Un mot contenant « * » est un texte.
func lireExclusions(s string) []exclusionTexte {
	var out []exclusionTexte
	for i, bout := range strings.Split(s, `"`) {
		// Un morceau sur deux est entre guillemets.
		if i%2 == 1 {
			if t := strings.TrimSpace(bout); strings.IndexFunc(t, lettreOuChiffre) >= 0 {
				out = append(out, exclusionTexte{Texte: t})
			}
			continue
		}
		for _, m := range strings.Fields(bout) {
			if strings.IndexFunc(m, lettreOuChiffre) < 0 {
				continue
			}
			if strings.Contains(m, "*") {
				out = append(out, exclusionTexte{Texte: m})
				continue
			}
			// Virgule, tiret, parenthèse autour du mot : retirés.
			m = strings.TrimFunc(m, func(r rune) bool { return !lettreOuChiffre(r) })
			out = append(out, exclusionTexte{Texte: m, Mot: true})
		}
	}
	return out
}

// ecrireExclusions : le contraire de lireExclusions.
func ecrireExclusions(l []exclusionTexte) string {
	var out []string
	for _, x := range l {
		if x.Mot {
			out = append(out, x.Texte)
		} else {
			out = append(out, `"`+x.Texte+`"`)
		}
	}
	return strings.Join(out, " ")
}

// separerExclusions : « nginx -health -"GET /ping" » → « nginx » et deux
// exclusions. Un tiret au milieu d'un mot (dhcp-lan), devant un autre tiret
// (--option) ou entre guillemets n'exclut rien.
func separerExclusions(q string) (string, []exclusionTexte) {
	if !strings.Contains(q, "-") {
		return q, nil
	}
	var garde []string
	var sans []exclusionTexte
	for q = strings.TrimSpace(q); q != ""; q = strings.TrimLeftFunc(q, unicode.IsSpace) {
		exclu := false
		if r, _ := utf8.DecodeRuneInString(q[1:]); q[0] == '-' && (r == '"' || lettreOuChiffre(r)) {
			exclu, q = true, q[1:]
		}
		fin := -1
		if q[0] == '"' { // jusqu'au guillemet fermant
			if j := strings.IndexByte(q[1:], '"'); j >= 0 {
				fin = j + 2
			}
		} else {
			fin = strings.IndexFunc(q, unicode.IsSpace)
		}
		if fin < 0 {
			fin = len(q)
		}
		if exclu {
			sans = append(sans, lireExclusions(q[:fin])...)
		} else {
			garde = append(garde, q[:fin])
		}
		q = q[fin:]
	}
	return strings.Join(garde, " "), sans
}

var reEtoiles = regexp.MustCompile(`\*+`)

const (
	motifExcluMax   = 100 // octets d'un message exclu
	motifExcluMinLu = 6   // lettres au moins : moins, trop de lignes partiraient
)

// texteAExclure : message type → texte pour « Exclure » : ses parties
// variables (nombres, adresses…), ses chiffres (« 12ms ») et ses guillemets
// deviennent « * ».
func texteAExclure(segs []motifs.Segment) string {
	var b strings.Builder
	for _, s := range segs {
		t := s.Texte
		if s.Var {
			t = "*"
		}
		t = strings.Map(func(r rune) rune {
			if r == '"' || unicode.IsDigit(r) || unicode.IsControl(r) || r == utf8.RuneError {
				return '*'
			}
			return r
		}, t)
		if n := motifExcluMax - b.Len(); len(t) > n {
			for n > 0 && !utf8.RuneStart(t[n]) {
				n--
			}
			b.WriteString(t[:n])
			break
		}
		b.WriteString(t)
	}
	t := strings.Trim(reEtoiles.ReplaceAllString(b.String(), "*"), "* ")
	lettres := 0
	for _, r := range t {
		if unicode.IsLetter(r) {
			lettres++
		}
	}
	if lettres < motifExcluMinLu {
		return ""
	}
	return t
}

// lienExclureMessage : la même recherche, sans les messages de cette forme.
func lienExclureMessage(v url.Values, f filtresLogs, segs []motifs.Segment) string {
	t := texteAExclure(segs)
	if t == "" {
		return ""
	}
	return lienLogsAvec(v, func(w url.Values) {
		w.Set("exclure", strings.TrimSpace(ecrireExclusions(f.Sans)+` "`+t+`"`))
		w.Del("motif")
	})
}
