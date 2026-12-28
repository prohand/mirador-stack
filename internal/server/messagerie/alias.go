// SPDX-License-Identifier: GPL-3.0-or-later

package messagerie

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
)

// Alias : une adresse qui en cache d'autres ; un domaine entier s'il commence
// par « @ ».
type Alias struct {
	Adresse string
	Vers    []string
	Actif   bool
}

// Internes : vos domaines d'après ce serveur ; ceux désactivés aussi, vus par
// une boîte ou un alias.
func (e Etat) Internes() map[string]bool {
	out := map[string]bool{}
	for d := range e.Domaines {
		out[strings.ToLower(d)] = true
	}
	for _, b := range e.Boites {
		out[domaine(b.Adresse)] = true
	}
	for _, a := range e.Alias {
		out[domaine(a.Adresse)] = true
	}
	return out
}

// Dehors : une adresse d'alias qui n'est pas chez vous. « null@localhost »,
// « spam@localhost » et « ham@localhost » sont des destinations de mailcow.
func Dehors(vers string, internes map[string]bool) bool {
	d := domaine(vers)
	return !strings.HasPrefix(vers, "@") && d != "" && d != "localhost" && !internes[d]
}

// Limite d'envoi réglée pour une boîte ou un domaine.
type Limite struct{ Objet, Regle string }

const maxAlias = 2000

func trierAlias(l []Alias) {
	slices.SortFunc(l, func(a, b Alias) int { return cmp.Compare(a.Adresse, b.Adresse) })
}

func (s *Suivi) lireAlias(ctx context.Context) error {
	var l []struct {
		Adresse string `json:"address"`
		Vers    string `json:"goto"`
		Actif   nombre `json:"active"`
	}
	if err := s.client.lire(ctx, "alias/all", &l); err != nil {
		return err
	}
	var d []struct {
		Alias string `json:"alias_domain"`
		Cible string `json:"target_domain"`
		Actif nombre `json:"active"`
	}
	if err := s.client.lire(ctx, "alias-domain/all", &d); err != nil {
		return err
	}
	var out []Alias
	for _, x := range l {
		a := Alias{Adresse: strings.ToLower(nettoyer(x.Adresse, 254)), Actif: x.Actif != 0}
		for v := range strings.SplitSeq(x.Vers, ",") {
			if v = strings.ToLower(nettoyer(strings.TrimSpace(v), 254)); v != "" && len(a.Vers) < maxDest {
				a.Vers = append(a.Vers, v)
			}
		}
		if a.Adresse != "" {
			out = append(out, a)
		}
	}
	for _, x := range d {
		if x.Alias != "" {
			out = append(out, Alias{Adresse: "@" + strings.ToLower(nettoyer(x.Alias, 253)), Vers: []string{"@" + strings.ToLower(nettoyer(x.Cible, 253))}, Actif: x.Actif != 0})
		}
	}
	trierAlias(out)
	s.poser(func(e *Etat) { e.Alias = out[:min(len(out), maxAlias)] })
	return nil
}

func (s *Suivi) lireLimites(ctx context.Context) error {
	var out []Limite
	for _, x := range []string{"rl-domain/all", "rl-mbox/all"} {
		var l []struct {
			Valeur  nombre `json:"value"`
			Cadre   string `json:"frame"`
			Boite   string `json:"mailbox"`
			Domaine string `json:"domain"`
		}
		if err := s.client.lire(ctx, x, &l); err != nil {
			return err
		}
		for _, y := range l {
			if o := cmp.Or(y.Boite, y.Domaine); o != "" && y.Valeur > 0 && len(out) < maxAlias {
				out = append(out, Limite{Objet: strings.ToLower(nettoyer(o, 254)), Regle: nettoyer(strconv.Itoa(int(y.Valeur))+"/"+y.Cadre, 20)})
			}
		}
	}
	s.poser(func(e *Etat) { e.Limites = out })
	return nil
}
