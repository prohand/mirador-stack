// SPDX-License-Identifier: GPL-3.0-or-later

// Package texte : textes venus des machines ou d'un fichier importé, avant de
// les montrer dans un message, un terminal ou un tableur (SPEC § 320).
package texte

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"
)

// invisible : caractère de contrôle, saut de ligne Unicode, ou caractère qui
// change le sens de lecture.
func invisible(r rune) bool {
	return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' ||
		r >= '\u202a' && r <= '\u202e' || r >= '\u2066' && r <= '\u2069'
}

// Ligne : le texte sur une seule ligne, sans caractère de contrôle, coupé à
// max caractères (0 : pas coupé).
func Ligne(s string, max int) string {
	if strings.IndexFunc(s, invisible) >= 0 {
		s = strings.Map(func(r rune) rune {
			if invisible(r) {
				return ' '
			}
			return r
		}, s)
	}
	if max > 0 && len(s) > max {
		if r := []rune(s); len(r) > max {
			s = string(r[:max-1]) + "…"
		}
	}
	return s
}

// Controles : le texte contient un caractère de contrôle (parcours d'octets,
// sans rien allouer).
func Controles(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == 0x7f || c == 0xc2 && i+1 < len(s) && s[i+1] < 0xa0 {
			return true
		}
	}
	return false
}

// CopierTerminal copie r dans w ; les caractères de contrôle (séquences qui
// commandent le terminal) deviennent « · ». Sauts de ligne et tabulations
// gardés.
func CopierTerminal(w io.Writer, r io.Reader) error {
	br, bw := bufio.NewReader(r), bufio.NewWriter(w)
	for {
		c, _, err := br.ReadRune()
		if errors.Is(err, io.EOF) {
			return bw.Flush()
		}
		if err != nil {
			return errors.Join(err, bw.Flush())
		}
		if invisible(c) && c != '\n' && c != '\t' {
			c = '·'
		}
		if _, err := bw.WriteRune(c); err != nil {
			return err
		}
	}
}

// reFormule : début d'une formule, en tête ou après un séparateur (un tableur
// français coupe au « ; », un anglais à la « , »).
var reFormule = regexp.MustCompile(`(^|[;,\t\r\n][\s"]*)([=+\-@\t\r])`)

// Cellule : case d'un export CSV où aucune formule n'est exécutée.
func Cellule(s string) string {
	if !strings.ContainsAny(s, "=+-@\t\r") {
		return s
	}
	return reFormule.ReplaceAllString(s, "$1'$2")
}

// VerifierYAML : fichier importé sans alias (« *nom » : quelques octets
// peuvent en devenir des milliards) ni texte de plus de max octets (0 : pas
// de limite).
func VerifierYAML(brut []byte, max int) error {
	var n yaml.Node
	if err := yaml.Unmarshal(brut, &n); err != nil {
		return fmt.Errorf("YAML illisible : %w", err)
	}
	var voir func(n *yaml.Node) error
	voir = func(n *yaml.Node) error {
		if n.Kind == yaml.AliasNode {
			return fmt.Errorf("YAML ligne %d : alias (« * ») non accepté", n.Line)
		}
		if max > 0 && len(n.Value) > max {
			return fmt.Errorf("YAML ligne %d : texte trop long (%d octets au plus)", n.Line, max)
		}
		for _, e := range n.Content {
			if err := voir(e); err != nil {
				return err
			}
		}
		return nil
	}
	return voir(&n)
}
