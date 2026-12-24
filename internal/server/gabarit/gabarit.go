// SPDX-License-Identifier: GPL-3.0-or-later

// Package gabarit : modèles de texte écrits dans l'interface (textes des
// règles d'alerte, messages), avec un travail borné (SPEC § 311).
//
// La syntaxe est celle des modèles de Go, qui n'a aucune limite : une largeur
// d'un milliard dans printf, une boucle d'un milliard de tours, ou un texte
// doublé trente fois occupaient toute la mémoire ou un cœur du serveur. Ici :
//   - une fonction de texte rend 64 Kio au plus ;
//   - chaque rendu a un budget de travail (tours de boucle, modèles appelés,
//     textes formés). Budget vide : erreur, et l'appelant met son texte de
//     secours. Un modèle ordinaire en utilise moins d'un centième.
package gabarit

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"text/template"
	"text/template/parse"
)

const (
	maxTexte = 64 << 10 // texte rendu par une fonction
	// Budgets : 1 par élément du modèle exécuté, et 1 par 64 octets formés par
	// une fonction. Message : 500 alertes avec un long texte, une demi-seconde
	// au pire. Texte d'une règle : formé à chaque évaluation pour chaque
	// alerte, donc bien plus petit (quelques millisecondes au pire).
	BudgetMessage = 1_000_000
	BudgetRegle   = 20_000
	// coutAppel : un modèle appelé ({{template}}), pour qu'un modèle qui
	// s'appelle lui-même s'arrête après 1 000 niveaux.
	coutAppel     = 1000
	maxLargeur    = 999 // largeur ou précision d'un printf
	octetsParCout = 64
	nomCompteur   = "_compter"
)

var (
	errBudget = errors.New("modèle trop long à calculer")
	errTexte  = fmt.Errorf("texte trop long (%d Kio au plus par fonction)", maxTexte>>10)
)

// Gabarit : modèle analysé. Peut servir plusieurs fois, un rendu à la fois.
type Gabarit struct {
	t      *template.Template
	budget int
	mu     sync.Mutex
	reste  int
}

// Lire analyse un texte. option : comme template.Option (clé absente).
func Lire(nom, texte, option string, budget int, fonctions template.FuncMap) (*Gabarit, error) {
	g := &Gabarit{budget: budget}
	f := maps.Clone(fonctions)
	if f == nil {
		f = template.FuncMap{}
	}
	maps.Copy(f, template.FuncMap{
		nomCompteur: func(n int) (string, error) { return "", g.payer(max(n, 1)) },
		"print":     g.print,
		"println":   g.println,
		"printf":    g.printf,
		"html":      func(a ...any) (string, error) { return g.echapper(template.HTMLEscapeString, a) },
		"js":        func(a ...any) (string, error) { return g.echapper(template.JSEscapeString, a) },
		"urlquery":  func(a ...any) (string, error) { return g.echapper(url.QueryEscape, a) },
	})
	t, err := template.New(nom).Option(option).Funcs(f).Parse(texte)
	if err != nil {
		return nil, err
	}
	for _, x := range t.Templates() {
		if x.Tree != nil && x.Root != nil && x.Name() != nom {
			if err := compterListe(x.Root, coutAppel); err != nil {
				return nil, err
			}
		}
	}
	if t.Tree != nil && t.Root != nil {
		if err := compterListe(t.Root, coutAppel); err != nil {
			return nil, err
		}
	}
	g.t = t
	return g, nil
}

// Modele : modèle analysé, pour en vérifier la forme.
func (g *Gabarit) Modele() *template.Template { return g.t }

// Rendre écrit le texte dans w. Erreur : ce qui est écrit ne vaut rien.
func (g *Gabarit) Rendre(w io.Writer, donnees any) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.reste = g.budget
	return g.t.Execute(w, donnees)
}

func (g *Gabarit) payer(n int) error {
	if g.reste -= n; g.reste < 0 {
		return errBudget
	}
	return nil
}

// --- Compteur posé dans les boucles et les modèles appelés ----------------------

// compterListe ajoute {{_compter N}} au début de l, et de chaque boucle dedans.
func compterListe(l *parse.ListNode, fixe int) error {
	n, err := compterNoeuds(l)
	if err != nil {
		return err
	}
	c, err := template.New("").Funcs(template.FuncMap{nomCompteur: func(int) string { return "" }}).
		Parse(fmt.Sprintf("{{%s %d}}", nomCompteur, n+fixe))
	if err != nil {
		return err
	}
	l.Nodes = append([]parse.Node{c.Root.Nodes[0]}, l.Nodes...)
	return nil
}

// compterNoeuds : nombre d'éléments de l (sans ceux des boucles, comptés à
// chaque tour). Pose aussi le compteur des boucles.
func compterNoeuds(l *parse.ListNode) (int, error) {
	if l == nil {
		return 0, nil
	}
	total := 0
	branche := func(b *parse.BranchNode) error {
		for _, x := range []*parse.ListNode{b.List, b.ElseList} {
			n, err := compterNoeuds(x)
			if err != nil {
				return err
			}
			total += n
		}
		return nil
	}
	for _, x := range l.Nodes {
		total++
		if a, ok := x.(*parse.ActionNode); ok {
			// Un élément par valeur lue ou fonction appelée.
			total += strings.Count(a.String(), " ") + 1
		}
		var err error
		switch x := x.(type) {
		case *parse.IfNode:
			err = branche(&x.BranchNode)
		case *parse.WithNode:
			err = branche(&x.BranchNode)
		case *parse.RangeNode:
			if err = compterListe(x.List, 1); err == nil {
				var n int
				n, err = compterNoeuds(x.ElseList)
				total += n
			}
		}
		if err != nil {
			return 0, err
		}
	}
	return total, nil
}

// --- Fonctions de texte -------------------------------------------------------------

// rendre : texte final d'une fonction, compté dans le budget.
func (g *Gabarit) rendre(s string) (string, error) {
	if len(s) > maxTexte {
		return "", errTexte
	}
	return s, g.payer(1 + len(s)/octetsParCout)
}

func estTexte(v any) bool { return v != nil && reflect.TypeOf(v).Kind() == reflect.String }

// assembler : comme fmt.Sprint (espace entre deux valeurs qui ne sont pas des
// textes) ou fmt.Sprintln (toujours une espace), en s'arrêtant à maxTexte.
func (g *Gabarit) assembler(a []any, toujours bool) (string, error) {
	var b strings.Builder
	for i, v := range a {
		if i > 0 && (toujours || !estTexte(v) && !estTexte(a[i-1])) {
			b.WriteByte(' ')
		}
		s, ok := v.(string)
		if !ok {
			s = fmt.Sprint(v)
		}
		if b.Len()+len(s) > maxTexte {
			return "", errTexte
		}
		b.WriteString(s)
	}
	return b.String(), nil
}

func (g *Gabarit) print(a ...any) (string, error) {
	s, err := g.assembler(a, false)
	if err != nil {
		return "", err
	}
	return g.rendre(s)
}

func (g *Gabarit) println(a ...any) (string, error) {
	s, err := g.assembler(a, true)
	if err != nil {
		return "", err
	}
	return g.rendre(s + "\n")
}

func (g *Gabarit) echapper(f func(string) string, a []any) (string, error) {
	s, err := g.assembler(a, false)
	if err != nil {
		return "", err
	}
	return g.rendre(f(s))
}

func (g *Gabarit) printf(format string, a ...any) (string, error) {
	reste, trop := maxTexte-len(format), false
	if reste < 0 {
		return "", errTexte
	}
	bornes := make([]any, len(a))
	for i, v := range a {
		bornes[i] = valeurBornee{v, &reste, &trop}
	}
	s := fmt.Sprintf(format, bornes...)
	if trop {
		return "", errTexte
	}
	return g.rendre(s)
}

// valeurBornee : valeur d'un printf. fmt l'appelle à chaque usage (%s, %[1]d…) ;
// elle n'écrit plus rien une fois la place prise.
type valeurBornee struct {
	v     any
	reste *int
	trop  *bool
}

func (x valeurBornee) Format(f fmt.State, verbe rune) {
	if *x.trop {
		return
	}
	l, _ := f.Width()
	p, _ := f.Precision()
	if l > maxLargeur || p > maxLargeur {
		*x.trop = true
		return
	}
	s := fmt.Sprintf(fmt.FormatString(f, verbe), x.v)
	if *x.reste -= len(s); *x.reste < 0 {
		*x.trop = true
		return
	}
	_, _ = io.WriteString(f, s)
}
