// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import "regexp"

// filtre garde en mémoire, pour chaque nom déjà vu, s'il est exclu ou non :
// l'expression régulière n'est évaluée qu'une fois par nom.
type filtre struct {
	re    *regexp.Regexp
	noms  map[string]bool // noms exacts retirés dans l'interface (SPEC.md § 21)
	vu    map[string]bool // nom → exclu ?
	maxVu int
}

func newFiltre(expr string, noms ...string) *filtre {
	f := &filtre{vu: make(map[string]bool), maxVu: 4096}
	if expr != "" {
		f.re = regexp.MustCompile(expr) // déjà validée par config.Valider
	}
	if len(noms) > 0 {
		f.noms = make(map[string]bool, len(noms))
		for _, n := range noms {
			f.noms[n] = true
		}
	}
	return f
}

// exclu dit si nom doit être ignoré. nom doit être une chaîne internée.
func (f *filtre) exclu(nom string) bool {
	if f.re == nil && f.noms == nil {
		return false
	}
	if e, ok := f.vu[nom]; ok {
		return e
	}
	if len(f.vu) >= f.maxVu {
		clear(f.vu)
	}
	e := f.noms[nom] || (f.re != nil && f.re.MatchString(nom))
	f.vu[nom] = e
	return e
}
