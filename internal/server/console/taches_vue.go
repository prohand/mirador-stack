// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"sort"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/taches"
)

// Tâches planifiées, suite (SPEC § 95, demande du 20/11 « fais tout ») :
//   - frise des 10 dernières exécutions (vert / rouge, durée au survol) ;
//   - tâches suivies regroupées par machine, filtre « en problème » ;

const caseFrise = 10 // exécutions montrées dans la frise

// caseFriseTache : une exécution de la frise.
type caseFriseTache struct {
	Classe string // ok, er, at (anormale)
	Titre  string // « 20/11 02:14 · OK · 12 min »
}

// dureeAnormale : e a duré bien plus que celles d'avant.
func dureeAnormale(avant []taches.Execution, e taches.Execution) bool {
	h := taches.DureeHabituelle(avant, e.Fin)
	return h > 0 && e.Duree() > 3*h && e.Duree()-h >= 5*time.Minute
}

// friseTacheL : exécutions de la plus ancienne à la plus récente, dans une
// langue (textes du survol).
func friseTacheL(l i18n.Langue, hist []taches.Execution) []caseFriseTache {
	n := min(caseFrise, len(hist))
	out := make([]caseFriseTache, 0, n)
	loc := fuseau.Load()
	for i := n - 1; i >= 0; i-- {
		e := hist[i]
		c := caseFriseTache{Classe: "ok", Titre: e.Fin.In(loc).Format("02/01 15:04") + " · OK"}
		if e.Code != 0 {
			c.Classe, c.Titre = "er", e.Fin.In(loc).Format("02/01 15:04")+" · "+i18n.Tf(l, "échec (code %d)", e.Code)
		} else if dureeAnormale(hist[i:], e) {
			c.Classe = "at"
		}
		if d := e.Duree(); d > 0 {
			c.Titre += " · " + i18n.Valeur(l, dureeLisible(d))
		}
		if c.Classe == "at" { // la raison du carré orange (SPEC § 626)
			c.Titre += ", " + i18n.Tf(l, "bien plus long que d'habitude (%s)", i18n.Valeur(l, dureeLisible(taches.DureeHabituelle(hist[i:], e.Fin))))
		}
		if e.Octets > 0 {
			c.Titre += " · " + i18n.Valeur(l, taches.TailleTexte(e.Octets))
		}
		out = append(out, c)
	}
	return out
}

// groupeTaches : tâches suivies d'une machine.
type groupeTaches struct {
	Machine    string // "" : signal curl sans machine
	Lignes     []ligneTache
	NbProbleme int
	Nb         int // tâches du groupe, même celles d'une liste coupée
}

// grouperTaches : par machine (machines en problème d'abord, puis par nom) ;
// dans un groupe, les tâches en problème d'abord.
func grouperTaches(ls []ligneTache, seulementProblemes bool) []groupeTaches {
	idx := map[string]int{}
	var out []groupeTaches
	for _, l := range ls {
		if seulementProblemes && !l.Etat.Probleme {
			continue
		}
		i, ok := idx[l.T.Machine]
		if !ok {
			i = len(out)
			idx[l.T.Machine] = i
			out = append(out, groupeTaches{Machine: l.T.Machine})
		}
		out[i].Lignes = append(out[i].Lignes, l)
		out[i].Nb++
		if l.Etat.Probleme {
			out[i].NbProbleme++
		}
	}
	for _, g := range out {
		sort.SliceStable(g.Lignes, func(i, j int) bool { return g.Lignes[i].Etat.Probleme && !g.Lignes[j].Etat.Probleme })
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if (a.NbProbleme > 0) != (b.NbProbleme > 0) {
			return a.NbProbleme > 0
		}
		if (a.Machine == "") != (b.Machine == "") {
			return b.Machine == "" // sans machine à la fin
		}
		return a.Machine < b.Machine
	})
	return out
}

// couperGroupesTaches : groupes d'une liste trop longue (SPEC § 625), avec les
// tâches en problème et les premières. Un groupe sans ligne montrée disparaît.
func couperGroupesTaches(q *req, gs []groupeTaches) ([]groupeTaches, listeCoupee) {
	var toutes []ligneTache
	for _, g := range gs {
		toutes = append(toutes, g.Lignes...)
	}
	lignes, coupee := couperListe(q, toutes, func(l ligneTache) bool { return l.Etat.Probleme })
	if coupee.Total == 0 {
		return gs, coupee
	}
	var out []groupeTaches
	for _, g := range gs {
		n := 0
		for n < len(lignes) && lignes[n].T.Machine == g.Machine {
			n++
		}
		if g.Lignes, lignes = lignes[:n], lignes[n:]; n > 0 {
			out = append(out, g)
		}
	}
	return out, coupee
}
