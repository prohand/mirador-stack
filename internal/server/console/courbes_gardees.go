// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

// courbesGardees : une courbe calculée est gardée 10 s (SPEC § 523).
// Plusieurs écrans ouverts sur le même tableau la demandent au même moment :
// un seul calcul PromQL au lieu d'un par écran. Le pas d'une courbe est de
// 15 s au moins : elle n'a pas le temps de vieillir.
//
// Comptes limités à un site ou à un groupe : rien n'est gardé ni repris
// (Console.courbe). Leurs mesures sont filtrées à la lecture ; une courbe
// d'un autre compte ne peut donc pas leur arriver.
type courbesGardees struct {
	mu      sync.Mutex
	l       map[string]jsonCourbe
	valeurs int // points gardés en tout
}

const (
	dureeCourbeGardee = 10 * time.Second
	// maxValeursGardees : environ 3 Mio (16 octets par point). Au-delà, la
	// courbe est calculée sans être gardée.
	maxValeursGardees = 200_000
)

// cleCourbe : tout ce dont le calcul dépend.
func cleCourbe(rs []Requete, unite string, vals map[string]string, debut, fin time.Time, pas, d time.Duration) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d %d %d %d %q", debut.Unix(), fin.Unix(), pas, d, unite)
	for _, r := range rs {
		fmt.Fprintf(&b, " %q %q", substituer(r.Expr, vals, pas, d), r.Legende)
	}
	return b.String()
}

func (g *courbesGardees) lire(cle string) (jsonCourbe, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	j, ok := g.l[cle]
	return j.copie(), ok
}

// garder : oubliée d'elle-même après 10 s, même si plus personne ne regarde.
func (g *courbesGardees) garder(cle string, j jsonCourbe) {
	n := len(j.X)
	for _, s := range j.Series {
		n += len(s.V)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.l[cle]; ok || g.valeurs+n > maxValeursGardees {
		return
	}
	if g.l == nil {
		g.l = map[string]jsonCourbe{}
	}
	g.l[cle] = j.copie()
	g.valeurs += n
	time.AfterFunc(dureeCourbeGardee, func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		delete(g.l, cle)
		g.valeurs -= n
	})
}

// copie : une page peut changer le nom d'une série ou ajouter les siennes ;
// les valeurs, elles, ne sont jamais changées et restent partagées.
func (j jsonCourbe) copie() jsonCourbe {
	j.Series = slices.Clone(j.Series)
	j.instances = slices.Clone(j.instances)
	return j
}
