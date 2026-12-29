// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strconv"

	"mirador-stack/internal/i18n"
)

// Ronds de la carte des attaques (SPEC § 515) : un par pays, sa surface selon
// le nombre d'adresses. Colorer le pays montrait surtout sa taille : 8 adresses
// en Russie se voyaient plus que 13 en Allemagne. L'Europe, trop serrée, a son
// zoom ; sur la carte du monde elle tient en un seul rond.

// rondCarte : position et taille dans le dessin (la carte ou le zoom).
type rondCarte struct {
	X, Y, R, Police float64 // Police 0 : trop petit pour un chiffre
	Code            string  // vide : le total de l'Europe
	Texte, Titre    string
	Lien            string // vide : pas de détail
	Choisi          bool
}

// zoneEurope : gauche, haut, largeur, hauteur du zoom sur la carte. Un pays y
// est si son centre y est.
var zoneEurope = [4]float64{468, 88, 116, 88}

// echelleEurope : agrandissement du zoom par rapport à la carte.
const echelleEurope = 2.3

func dansEurope(p [2]float64) bool {
	z := zoneEurope
	return p[0] >= z[0] && p[0] <= z[0]+z[2] && p[1] >= z[1] && p[1] <= z[1]+z[3]
}

// milieuxRonds : longitude et latitude, là où le centre calculé (centresPays)
// tombe mal pour un rond : tout au nord du Canada, sur « vos serveurs » en
// France.
var milieuxRonds = map[string][2]float64{
	"FR": {2.4, 46.2}, "CA": {-106, 56}, "US": {-98.5, 39.5}, "CN": {104, 35}, "RU": {95, 61}, "CL": {-71, -33},
	"NO": {9.5, 61.5}, "SE": {15, 60.5}, "GB": {-1.5, 52.8}, "IT": {12.5, 42.8}, "VN": {107, 16}, "ID": {113, -2},
}

func centreRond(code string) ([2]float64, bool) {
	if p, ok := milieuxRonds[code]; ok {
		x, y := projeterLonLat(p[0], p[1])
		return [2]float64{x, y}, true
	}
	c, ok := centresPays[code]
	return c, ok
}

// paysDuZoom : contours qui touchent la zone de l'Europe, une fois pour toutes.
var paysDuZoom = func() []string {
	var out []string
	re := regexp.MustCompile(`[ML](-?[0-9.]+) (-?[0-9.]+)`)
	for _, p := range paysCarte {
		x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
		for _, m := range re.FindAllStringSubmatch(reprojeterChemin(p.D), -1) {
			x, _ := strconv.ParseFloat(m[1], 64)
			y, _ := strconv.ParseFloat(m[2], 64)
			x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
		}
		if z := zoneEurope; x1 >= z[0] && x0 <= z[0]+z[2] && y1 >= z[1] && y0 <= z[1]+z[3] {
			out = append(out, p.Code)
		}
	}
	return out
}()

// Taille des ronds, sur la carte du monde.
const (
	rayonMin, rayonMax = 4.0, 30.0
	policeMin          = 8.5
	policeMax          = 14.0
	ecartMax           = 16.0 // un rond ne s'éloigne pas plus de son pays
)

// rondsAttaques : les ronds du monde et ceux du zoom. par : adresses par pays ;
// remplir complète chaque rond (titre, lien).
func rondsAttaques(l i18n.Langue, par map[string]int, maison [2]float64, remplir func(code string, n int, r *rondCarte)) (monde, europe []rondCarte) {
	var m, e []lieuRond
	plus, somme := 1, 0
	for code, n := range par {
		p, ok := centreRond(code)
		if n <= 0 || !ok {
			continue
		}
		if dansEurope(p) {
			e, somme = append(e, lieuRond{code, n, p}), somme+n
		} else {
			m = append(m, lieuRond{code, n, p})
		}
		plus = max(plus, n)
	}
	if somme > 0 {
		m = append(m, lieuRond{"", somme, [2]float64{zoneEurope[0] + zoneEurope[2]/2, zoneEurope[1] + zoneEurope[3]/2}})
		plus = max(plus, somme)
	}
	return poserRonds(l, m, plus, 1, maison, remplir), poserRonds(l, e, plus, echelleEurope, maison, remplir)
}

// lieuRond : un nombre à montrer, et où.
type lieuRond struct {
	code string
	n    int
	p    [2]float64
}

func trierLieux(l []lieuRond) {
	slices.SortFunc(l, func(a, b lieuRond) int { return cmp.Or(cmp.Compare(b.n, a.n), cmp.Compare(a.code, b.code)) })
}

// poserRonds : taille, chiffre et place des ronds d'un dessin. plus : le plus
// grand nombre des deux dessins, pour des tailles comparables.
func poserRonds(l i18n.Langue, lieux []lieuRond, plus int, echelle float64, maison [2]float64, remplir func(code string, n int, r *rondCarte)) (out []rondCarte) {
	trierLieux(lieux)
	for _, x := range lieux {
		r := rondCarte{Code: x.code, X: x.p[0], Y: x.p[1], R: rayonMin + (rayonMax-rayonMin)*math.Sqrt(float64(x.n)/float64(plus)), Texte: i18n.Valeur(l, nombreBulle(x.n))}
		// Le chiffre tient dans le rond, sinon il reste dans l'infobulle.
		if f := min(policeMax, 1.75*r.R/(.62*float64(max(1, len([]rune(r.Texte)))))); f >= policeMin && r.R >= 7 {
			r.Police = f / echelle
		}
		r.R /= echelle
		remplir(x.code, x.n, &r)
		out = append(out, r)
	}
	var fixe *[2]float64
	if echelle != 1 || !dansEurope(maison) {
		fixe = &maison
	}
	ecarter(out, echelle, fixe)
	return out
}

// rondsPays : les ronds des cartes où la couleur du pays dit déjà le nombre
// (Flux bloqués, Trafic web ; SPEC § 539). Seuls les premiers pays ont un rond,
// et l'Europe n'est chiffrée que dans son zoom.
type rondsPays struct {
	Monde, Europe []rondCarte
	PaysZoom      []string
	Zone          [4]float64
	MaisonZoom    bool // « vos serveurs » est dans le zoom
}

const (
	rondsMonde   = 5
	rondsDEurope = 8
)

func rondsDesPays(l i18n.Langue, par map[string]int, maison [2]float64, lien func(code string) string) rondsPays {
	var m, e []lieuRond
	for code, n := range par {
		p, ok := centreRond(code)
		switch {
		case n <= 0 || !ok:
		case dansEurope(p):
			e = append(e, lieuRond{code, n, p})
		default:
			m = append(m, lieuRond{code, n, p})
		}
	}
	trierLieux(m)
	trierLieux(e)
	m, e = m[:min(len(m), rondsMonde)], e[:min(len(e), rondsDEurope)]
	plus := 1
	for _, x := range append(slices.Clone(m), e...) {
		plus = max(plus, x.n)
	}
	remplir := func(code string, n int, r *rondCarte) {
		r.Titre, r.Lien = nomPaysCarte(l, code)+deuxPointsOutils(l)+i18n.Valeur(l, nombreLisible(n)), lien(code)
	}
	return rondsPays{Monde: poserRonds(l, m, plus, 1, maison, remplir), Europe: poserRonds(l, e, plus, echelleEurope, maison, remplir),
		PaysZoom: paysDuZoom, Zone: zoneEurope, MaisonZoom: dansEurope(maison)}
}

// ecarter : deux ronds l'un sur l'autre se poussent, sans quitter leur pays de
// plus d'ecartMax. fixe : « vos serveurs », qui ne bouge pas.
func ecarter(l []rondCarte, echelle float64, fixe *[2]float64) {
	depart := make([][2]float64, len(l))
	for i, r := range l {
		depart[i] = [2]float64{r.X, r.Y}
	}
	for range 40 {
		bouge := false
		pousser := func(a, b *rondCarte, bx, by, br float64) {
			dx, dy := bx-a.X, by-a.Y
			h := math.Hypot(dx, dy)
			if h < .01 {
				dx, dy, h = 0, -1, 1 // au même endroit : l'un descend
			}
			trop := a.R + br + 1/echelle - h
			if trop <= .05 {
				return
			}
			bouge = true
			if b == nil {
				a.X, a.Y = a.X-dx/h*trop, a.Y-dy/h*trop
				return
			}
			a.X, a.Y = a.X-dx/h*trop/2, a.Y-dy/h*trop/2
			b.X, b.Y = b.X+dx/h*trop/2, b.Y+dy/h*trop/2
		}
		for i := range l {
			for j := i + 1; j < len(l); j++ {
				pousser(&l[i], &l[j], l[j].X, l[j].Y, l[j].R)
			}
			if fixe != nil {
				pousser(&l[i], nil, fixe[0], fixe[1], 5/echelle)
			}
			dx, dy := l[i].X-depart[i][0], l[i].Y-depart[i][1]
			if h := math.Hypot(dx, dy); h > ecartMax/echelle {
				l[i].X, l[i].Y = depart[i][0]+dx/h*ecartMax/echelle, depart[i][1]+dy/h*ecartMax/echelle
			}
		}
		if !bouge {
			return
		}
	}
}
