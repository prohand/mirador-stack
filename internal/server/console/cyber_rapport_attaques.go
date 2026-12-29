// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	"mirador-stack/internal/i18n"
)

// D'où viennent les attaques, dans le rapport du mois (SPEC § 516). Les
// adresses s'effacent après 7 jours : chaque heure, le nombre d'adresses du
// jour qui ont passé le pare-feu est noté, par pays et par réseau. Aucune
// adresse n'est gardée dans le rapport.

const (
	paysParJour     = 40
	reseauxParJour  = 20
	originesRapport = 5
)

// aNoter : ce jour du mois est à lire (les deux derniers changent encore).
func (r *rapportMois) aNoter(jour string, age int) bool {
	return jour[:7] == r.Mois && (age < 2 || !r.Jours[jour].Vu)
}

func (c *Console) attaquesRapport(ctx context.Context, r *rapportMois, t time.Time) {
	auj := debutJour(t)
	nomJour := func(age int) string {
		return time.Unix(auj-int64(age)*86400, 0).UTC().Format(time.DateOnly)
	}
	jours := 0
	for age := range joursCompares {
		if r.aNoter(nomJour(age), age) {
			jours = age + 1
		}
	}
	if jours == 0 {
		return
	}
	par, complet := c.passagesParJour(ctx, jours, t)
	l := make([][]string, jours)
	for k, a := range par {
		if a.Passe() {
			l[k.jour] = append(l[k.jour], k.ip)
		}
	}
	if r.Jours == nil {
		r.Jours = map[string]jourRapport{}
	}
	for age, ips := range l {
		jour := nomJour(age)
		if !r.aNoter(jour, age) {
			continue
		}
		x := r.Jours[jour]
		// Moins d'adresses qu'à la lecture d'avant : des lignes sont déjà
		// effacées, les premiers chiffres restent.
		if len(ips) >= x.Adresses {
			x.Adresses = len(ips)
			pays, reseaux := map[string]int{}, map[string]int{}
			for _, ip := range ips {
				if p := paysDeTexte(c, ip); p != "" {
					pays[p]++
				}
			}
			slices.Sort(ips)
			for _, n := range c.reseauxDe(ips[:min(len(ips), maxReseauxPays)]) {
				if n.Nom != "" {
					reseaux[n.Nom]++
				}
			}
			x.Pays, x.Reseaux = plusGros(pays, paysParJour), plusGros(reseaux, reseauxParJour)
		}
		x.Vu = x.Vu || complet
		r.Jours[jour] = x
	}
}

// plusGros : les n plus gros comptes.
func plusGros(par map[string]int, n int) map[string]int {
	noms := slices.SortedFunc(maps.Keys(par), func(a, b string) int { return cmp.Or(cmp.Compare(par[b], par[a]), cmp.Compare(a, b)) })
	for _, nom := range noms[min(len(noms), n):] {
		delete(par, nom)
	}
	return par
}

// origines : sommes d'un mois. Une adresse compte une fois par jour.
type origines struct {
	Adresses      int
	Pays, Reseaux map[string]int
	Depuis        string // premier jour noté (AAAA-MM-JJ) ; vide : aucun
}

// originesDe : jusqu'au jour donné compris (AAAA-MM-JJ).
func originesDe(jours map[string]jourRapport, dernier string) origines {
	o := origines{Pays: map[string]int{}, Reseaux: map[string]int{}}
	for j, x := range jours {
		if j > dernier {
			continue
		}
		o.Adresses += x.Adresses
		for p, n := range x.Pays {
			o.Pays[p] += n
		}
		for p, n := range x.Reseaux {
			o.Reseaux[p] += n
		}
		if x.Vu && (o.Depuis == "" || j < o.Depuis) {
			o.Depuis = j
		}
	}
	return o
}

// entier : noté dès le premier jour du mois ; sinon, pas de comparaison.
func (o origines) entier() bool { return len(o.Depuis) == 10 && o.Depuis[8:] == "01" }

// ligneOrigine : un pays ou un réseau du rapport.
type ligneOrigine struct {
	Code, Nom string
	N, Avant  int
}

type vueOrigines struct {
	Adresses, Avant int
	Pays, Reseaux   []ligneOrigine
	Depuis          time.Time // zéro : tout le mois
	Compare         bool
}

func vueDesOrigines(l i18n.Langue, o, avant origines) (v vueOrigines) {
	v.Adresses = o.Adresses
	if v.Compare = o.entier() && avant.entier(); v.Compare {
		v.Avant = avant.Adresses
	}
	if d, err := time.ParseInLocation(time.DateOnly, o.Depuis, fuseau.Load()); err == nil && !o.entier() {
		v.Depuis = d
	}
	lignes := func(par, avant map[string]int, pays bool) (out []ligneOrigine) {
		for cle, n := range par {
			x := ligneOrigine{Nom: cle, N: n}
			if pays {
				x.Code, x.Nom = cle, nomPaysCarte(l, cle)
			}
			if v.Compare {
				x.Avant = avant[cle]
			}
			out = append(out, x)
		}
		slices.SortFunc(out, func(a, b ligneOrigine) int { return cmp.Or(cmp.Compare(b.N, a.N), cmp.Compare(a.Nom, b.Nom)) })
		return out[:min(len(out), originesRapport)]
	}
	v.Pays, v.Reseaux = lignes(o.Pays, avant.Pays, true), lignes(o.Reseaux, avant.Reseaux, false)
	return v
}
