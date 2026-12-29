// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"math"
	"sort"
	"strconv"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/fluxbloques"
	"mirador-stack/internal/server/traficweb"
)

// Carte du monde de la page Trafic web (SPEC § 242) : d'où viennent les
// requêtes. Même fond que la carte des flux bloqués (Natural Earth,
// Equal Earth), dessiné côté serveur ; en bleu (des visiteurs, pas des
// menaces).
//   - Historique : pays colorés (log du nombre), bulles chiffrées et traits
//     des 5 premiers vers « vos serveurs », clic : requêtes de ce pays.
//   - En direct : même carte, tous les pays à 0 ; la page la recolore
//     chaque seconde (pays des 60 dernières secondes) et trace un trait
//     animé depuis chaque pays actif (31-web-traffic-live.js).

// carteTWVue : ce que le gabarit dessine.
type carteTWVue struct {
	Pays         []paysVue
	Bord, Grille string
	Maison       [2]float64
	Bulles       []bulleFlux // CrowdSec
	Ronds        rondsPays   // trafic web
	Traits       []string    // chemins SVG des traits (pays → vos serveurs)
	NbPays       int
	Centres      string // direct : centre de chaque pays (JSON)
}

// bullesTW, traitsTW : pays mis en avant sur la carte de l'historique.
const bullesTW = 5

// maisonCarte : point « vos serveurs » : le pays réglé pour la carte des
// flux bloqués (Réglages › Interface), France par défaut.
func (c *Console) maisonCarte(ctx context.Context) [2]float64 {
	if centre, ok := centresPays[lireInterface(ctx, c.db).PaysCarte]; ok {
		return centre
	}
	return centresPays["FR"]
}

// codeISOValide : code pays à deux lettres majuscules.
func codeISOValide(s string) bool {
	return len(s) == 2 && s[0] >= 'A' && s[0] <= 'Z' && s[1] >= 'A' && s[1] <= 'Z'
}

// carteMondeL : pays de la carte avec leur niveau, noms dans la langue
// (copie : la liste des contours reste commune).
func carteMondeL(l i18n.Langue, par map[string]int) []paysVue {
	out := carteFlux(par)
	if l == i18n.EN {
		for i := range out {
			if en, ok := nomsPaysEN[out[i].Code]; ok {
				out[i].Nom = en
			}
		}
	}
	return out
}

// arcVers : trait courbe d'un pays vers vos serveurs (même forme que les
// traits des flux bloqués et du direct).
func arcVers(x, y float64, m [2]float64) string {
	mx, my := (x+m[0])/2, math.Min(y, m[1])-math.Abs(x-m[0])*0.25-12
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) }
	return "M" + f(x) + " " + f(y) + " Q" + f(mx) + " " + f(my) + " " + f(m[0]) + " " + f(m[1])
}

// carteHeuresTW : carte de l'historique ; nil sans pays reçu (GeoIP coupée :
// le classement « Pays » dit comment l'activer).
func carteHeuresTW(l i18n.Langue, pays []traficweb.Classement, maison [2]float64, lien func(code string) string) *carteTWVue {
	par := make(map[string]int, len(pays))
	for _, x := range pays {
		if codeISOValide(x.Nom) && x.N > 0 {
			par[x.Nom] += int(min(x.N, 1<<31-1))
		}
	}
	if len(par) == 0 {
		return nil
	}
	k := carteParPays(l, par, maison)
	k.Bulles, k.Traits, k.Ronds = nil, nil, rondsDesPays(l, par, maison, lien)
	for _, r := range k.Ronds.Monde {
		if centresPays[r.Code] != maison {
			k.Traits = append(k.Traits, arcVers(r.X, r.Y, maison))
		}
	}
	return k
}

// carteParPays : pays colorés, bulles et traits des premiers (trafic web,
// CrowdSec).
func carteParPays(l i18n.Langue, par map[string]int, maison [2]float64) *carteTWVue {
	k := &carteTWVue{Pays: carteMondeL(l, par), Bord: bordCarte, Grille: grilleCarte, Maison: maison, NbPays: len(par)}
	// Les plus actifs : bulles chiffrées et traits vers vos serveurs.
	tri := make([]fluxbloques.Compte, 0, len(par))
	for code, n := range par {
		tri = append(tri, fluxbloques.Compte{Nom: code, N: n})
	}
	sort.Slice(tri, func(i, j int) bool {
		if tri[i].N != tri[j].N {
			return tri[i].N > tri[j].N
		}
		return tri[i].Nom < tri[j].Nom
	})
	if len(tri) > bullesTW {
		tri = tri[:bullesTW]
	}
	k.Bulles = bullesFluxL(l, tri)
	for _, x := range tri {
		if c, ok := centreRond(x.Nom); ok && centresPays[x.Nom] != maison {
			k.Traits = append(k.Traits, arcVers(c[0], c[1], maison))
		}
	}
	return k
}

// carteDirectTW : carte du direct, tous les pays à 0 (la page la colore).
func carteDirectTW(l i18n.Langue, maison [2]float64) *carteTWVue {
	return &carteTWVue{Pays: carteMondeL(l, nil), Bord: bordCarte, Grille: grilleCarte, Maison: maison, Centres: centresJSON}
}
