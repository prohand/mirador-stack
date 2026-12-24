// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql/parser"
)

// Étiquettes fabriquées par une expression (SPEC § 312).
//
// label_replace et label_join écrivent une nouvelle étiquette, et peuvent se
// suivre : chacun qui recopie deux fois la précédente double sa taille. Trente
// à la suite remplissaient la mémoire du serveur, avec une seule série.
//
// La taille est majorée en lisant l'expression, sans les données : la même
// expression est donc toujours acceptée, ou toujours refusée, quoi qu'envoient
// les machines. On compte, pour chaque étiquette fabriquée :
//   - les copies d'une étiquette reçue (1 Kio au plus chacune) ;
//   - le texte écrit dans l'expression.
//
// Le total est limité pour toute la série. Joindre dix étiquettes, ou en
// refaire trois avec « $1-$2 », est très loin de la limite.
const (
	copiesMax      = 32
	texteFabriqMax = 1024
	texteCompte    = 32 // nombre écrit par count_values
)

type tailleEtq struct{ copies, texte int }

func (t tailleEtq) plus(o tailleEtq) tailleEtq {
	return tailleEtq{t.copies + o.copies, t.texte + o.texte}
}

// fabriquees : étiquettes écrites par l'expression. Absente : reçue telle
// quelle d'une machine (déjà limitée à la réception).
type fabriquees map[string]tailleEtq

func (f fabriquees) de(nom string) tailleEtq {
	if t, ok := f[nom]; ok {
		return t
	}
	return tailleEtq{copies: 1}
}

func (f fabriquees) verifier() (fabriquees, error) {
	var total tailleEtq
	for _, t := range f {
		// Borné ici à chaque étape : pas de dépassement d'entier possible.
		total = total.plus(t)
		if total.copies > copiesMax || total.texte > texteFabriqMax {
			return nil, fmt.Errorf("trop de texte dans les étiquettes (label_replace, label_join, absent) : %d copies d'une étiquette et %d octets écrits au plus",
				copiesMax, texteFabriqMax)
		}
	}
	return f, nil
}

// reunir : le plus grand des deux pour chaque étiquette (reçue d'un côté,
// fabriquée de l'autre : une copie au moins).
func reunir(a, b fabriquees) fabriquees {
	out := fabriquees{}
	for _, f := range []fabriquees{a, b} {
		for n := range f {
			x, y := a.de(n), b.de(n)
			out[n] = tailleEtq{max(x.copies, y.copies), max(x.texte, y.texte)}
		}
	}
	return out
}

// texteDe : argument texte (entre parenthèses ou non).
func texteDe(e parser.Expr) string {
	for {
		switch x := e.(type) {
		case *parser.ParenExpr:
			e = x.Expr
		case *parser.StepInvariantExpr:
			e = x.Expr
		case *parser.StringLiteral:
			return x.Val
		default:
			return ""
		}
	}
}

// etiquettesFabriquees parcourt l'expression ; erreur si une étape dépasse les
// limites. sousRequete : dans une fenêtre [..:..].
func etiquettesFabriquees(e parser.Expr, sousRequete bool) (fabriquees, error) {
	switch x := e.(type) {
	case nil:
		return nil, nil
	case *parser.ParenExpr:
		return etiquettesFabriquees(x.Expr, sousRequete)
	case *parser.StepInvariantExpr:
		return etiquettesFabriquees(x.Expr, sousRequete)
	case *parser.UnaryExpr:
		return etiquettesFabriquees(x.Expr, sousRequete)
	case *parser.SubqueryExpr:
		return etiquettesFabriquees(x.Expr, true)
	case *parser.MatrixSelector, *parser.VectorSelector, *parser.NumberLiteral, *parser.StringLiteral:
		return nil, nil
	case *parser.AggregateExpr:
		f, err := etiquettesFabriquees(x.Expr, sousRequete)
		if err != nil || x.Op != parser.COUNT_VALUES {
			return f, err
		}
		if sousRequete {
			// Une série par valeur ET par pas : des centaines de milliers.
			return nil, errors.New("count_values n'est pas permis dans une fenêtre [..:..]")
		}
		f = maps.Clone(f)
		if f == nil {
			f = fabriquees{}
		}
		f[texteDe(x.Param)] = tailleEtq{texte: texteCompte}
		return f.verifier()
	case *parser.BinaryExpr:
		g, err := etiquettesFabriquees(x.LHS, sousRequete)
		if err != nil {
			return nil, err
		}
		d, err := etiquettesFabriquees(x.RHS, sousRequete)
		if err != nil {
			return nil, err
		}
		if x.VectorMatching == nil || len(x.VectorMatching.Include) == 0 {
			return reunir(g, d).verifier()
		}
		// group_left (a) : les étiquettes citées viennent de l'autre côté.
		plusieurs, une := g, d
		if x.VectorMatching.Card == parser.CardOneToMany {
			plusieurs, une = d, g
		}
		f := maps.Clone(plusieurs)
		if f == nil {
			f = fabriquees{}
		}
		for _, n := range x.VectorMatching.Include {
			f[n] = une.de(n)
		}
		return f.verifier()
	case *parser.Call:
		return fonctionFabrique(x, sousRequete)
	}
	return nil, fmt.Errorf("expression : %T non permis", e)
}

func fonctionFabrique(x *parser.Call, sousRequete bool) (fabriquees, error) {
	var f fabriquees
	for _, a := range x.Args {
		g, err := etiquettesFabriquees(a, sousRequete)
		if err != nil {
			return nil, err
		}
		f = reunir(f, g)
	}
	switch x.Func.Name {
	case "label_replace": // (série, dst, texte, src, expression régulière)
		if len(x.Args) < 4 {
			return f, nil
		}
		dst, texte, src := texteDe(x.Args[1]), texteDe(x.Args[2]), f.de(texteDe(x.Args[3]))
		t := tailleEtq{texte: len(texte)}
		// Chaque « $1 » recopie au plus toute l'étiquette lue. Borné tout de
		// suite : texte fait 4 Kio au plus, src est déjà sous les limites.
		n := strings.Count(texte, "$")
		t = t.plus(tailleEtq{n * src.copies, n * src.texte})
		avant := f.de(dst) // gardée telle quelle si l'expression régulière ne correspond pas
		t = tailleEtq{max(t.copies, avant.copies), max(t.texte, avant.texte)}
		f = maps.Clone(f)
		if f == nil {
			f = fabriquees{}
		}
		f[dst] = t
	case "label_join": // (série, dst, séparateur, src…)
		if len(x.Args) < 3 {
			return f, nil
		}
		var t tailleEtq
		sep := len(texteDe(x.Args[2]))
		for i, a := range x.Args[3:] {
			t = t.plus(f.de(texteDe(a)))
			if i > 0 {
				t.texte += sep
			}
		}
		dst := texteDe(x.Args[1])
		f = maps.Clone(f)
		if f == nil {
			f = fabriquees{}
		}
		f[dst] = t
	case "absent", "absent_over_time":
		// La série rendue porte les filtres « = » écrits dans l'expression.
		f = fabriquees{}
		parser.Inspect(x, func(n parser.Node, _ []parser.Node) error {
			if vs, ok := n.(*parser.VectorSelector); ok {
				for _, m := range vs.LabelMatchers {
					if m.Name != "__name__" && m.Type == labels.MatchEqual {
						f[m.Name] = tailleEtq{texte: len(m.Value)}
					}
				}
			}
			return nil
		})
	}
	return f.verifier()
}

// compteValeurs : l'expression contient count_values, qui fait une série par
// valeur différente (Lecteur.Plage : moins de pas, moins de points).
func compteValeurs(e parser.Expr) bool {
	trouve := false
	parser.Inspect(e, func(n parser.Node, _ []parser.Node) error {
		a, ok := n.(*parser.AggregateExpr)
		trouve = trouve || ok && a.Op == parser.COUNT_VALUES
		return nil
	})
	return trouve
}
