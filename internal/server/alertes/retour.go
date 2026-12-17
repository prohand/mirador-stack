// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"errors"

	"github.com/prometheus/prometheus/promql/parser"
)

// Seuil de retour (hystérésis, SPEC § 224.11 ; idée retenue de Nyx au
// § 12.1, jamais faite jusqu'ici).
//
// Une valeur qui oscille autour du seuil (CPU à 89, 91, 89, 92 %) ouvrait
// et fermait l'alerte sans arrêt ; « garder » retardait seulement la fin.
// Avec une marge, une alerte déjà active reste active tant que la valeur
// n'a pas franchi le seuil de la marge dans l'autre sens.
//
// Principe : le moteur évalue en plus, seulement quand la règle a une
// alerte active, l'expression « de retour » : la même, avec le seuil
// déplacé de la marge (« x > 90 » → « x > (90) - 5 »). Une alerte active
// encore vue par cette expression reste ouverte. Une alerte nouvelle se
// déclenche toujours au seuil de la règle.
//
// Coût : une requête de plus par évaluation, seulement pour les règles à
// marge qui ont une alerte en cours. Rien en base.

// MargeRetourMax : borne de la marge (dans l'unité de la valeur).
const MargeRetourMax = 1e9

// ErrSansComparaison : la règle n'a pas de comparaison dont on peut
// déplacer le seuil.
var ErrSansComparaison = errors.New("marge de retour impossible : la condition doit être une comparaison « > », « >= », « < » ou « <= » (sans « bool »)")

// ExprRetour : expression de retour d'une règle (voir plus haut). Suit,
// comme ExprOuiNon, les parenthèses et la partie gauche de « and » et
// « unless » (« x > 90 and y » : seul le seuil de x bouge).
func ExprRetour(expr string, marge float64) (string, error) {
	e, err := AnalyserExpr(expr)
	if err != nil {
		return "", err
	}
	noeud := &e
	for {
		switch x := (*noeud).(type) {
		case *parser.ParenExpr:
			noeud = &x.Expr
			continue
		case *parser.BinaryExpr:
			if x.Op == parser.LAND || x.Op == parser.LUNLESS {
				noeud = &x.LHS
				continue
			}
			if x.ReturnBool {
				return "", ErrSansComparaison
			}
			op := parser.ItemType(0)
			switch x.Op {
			case parser.GTR, parser.GTE: // alerte au-dessus : fin plus bas
				op = parser.SUB
			case parser.LSS, parser.LTE: // alerte en dessous : fin plus haut
				op = parser.ADD
			default:
				return "", ErrSansComparaison
			}
			x.RHS = &parser.BinaryExpr{Op: op, LHS: &parser.ParenExpr{Expr: x.RHS}, RHS: &parser.NumberLiteral{Val: marge}}
			s := e.String()
			if _, err := AnalyserExpr(s); err != nil { // garde-fou : jamais une expression illisible
				return "", err
			}
			return s, nil
		}
		return "", ErrSansComparaison
	}
}

// ExprAuDessus : la condition est « valeur au-dessus d'un seuil » (« > »
// ou « >= », éventuellement suivie de « and » / « unless ») : plus la
// valeur monte, pire c'est (SPEC § 224.15).
func ExprAuDessus(expr string) bool {
	e, err := AnalyserExpr(expr)
	if err != nil {
		return false
	}
	for {
		switch x := e.(type) {
		case *parser.ParenExpr:
			e = x.Expr
			continue
		case *parser.BinaryExpr:
			if x.Op == parser.LAND || x.Op == parser.LUNLESS {
				e = x.LHS
				continue
			}
			return !x.ReturnBool && (x.Op == parser.GTR || x.Op == parser.GTE)
		}
		return false
	}
}
