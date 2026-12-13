// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"maps"
	"net/url"
	"slices"
	"strings"
	"unicode"
)

// Sélecteur de machines commun (demande du 13/12, SPEC § 216) : le même
// sur toutes les pages où l'on choisit des machines, pensé pour un grand
// parc (essayé avec 5 000 machines).
//   - La page n'envoie que les machines déjà choisies (« puces ») ; la
//     recherche demande les autres au serveur, 50 au plus à la fois
//     (GET /data/machine-search) : la page reste légère quel que soit le parc.
//   - Filtres site et groupe ; « Tout cocher » ; raccourcis « tout le
//     site X » / « tout le groupe Y » là où la page sait les suivre.
//   - Sans script : un champ où coller des noms (séparés par des virgules,
//     des espaces ou des retours à la ligne).
// Gabarit : « choix-machines » (morceaux.html) ; script : js/30-machine-picker.js.

// resultatsMax : machines renvoyées au plus par une recherche.
const resultatsMax = 50

// choixMax : valeurs lues au plus dans un formulaire (le reste est ignoré).
const choixMax = 5000

// puceMachine : une valeur choisie, montrée en « puce » (machine, site:X
// ou groupe:X).
type puceMachine struct {
	Valeur, Texte string
}

// lireChoix : valeurs d'un sélecteur envoyées par un formulaire POST.
func lireChoix(q *req, nom, ajout string) []string {
	_ = q.r.ParseForm()
	return lireChoixValeurs(q.r.PostForm, nom, ajout)
}

// lireChoixValeurs : valeurs d'un sélecteur (cases cochées + champ
// « coller une liste »), sans doublon, dans l'ordre.
func lireChoixValeurs(vals url.Values, nom, ajout string) []string {
	var out []string
	vu := map[string]bool{}
	brut := append([]string(nil), vals[nom]...)
	if ajout != "" {
		brut = append(brut, strings.FieldsFunc(vals.Get(ajout), func(r rune) bool {
			return r == ',' || r == ';' || unicode.IsSpace(r) // un nom n'a jamais d'espace
		})...)
	}
	for _, v := range brut {
		if v = strings.TrimSpace(v); v != "" && !vu[v] && len(out) < choixMax {
			vu[v] = true
			out = append(out, v)
		}
	}
	return out
}

// parcMachines : machines du parc (hors refusées) et leurs sites / groupes.
type parcMachines struct {
	noms    []string
	site    map[string]string // machine → site
	groupe  map[string]string // machine → groupe
	nbSite  map[string]int
	nbGroup map[string]int
}

// parcChoix : lecture légère (nom, site, groupe), pas la fiche complète
// des machines : la recherche est appelée à chaque frappe (mesure du
// 13/12 à 5 000 machines : 11 Mio et 15 ms par appel avec la fiche
// complète). Compte limité (SPEC § 176) : seulement son périmètre.
func (c *Console) parcChoix(ctx context.Context) (parcMachines, error) {
	p := parcMachines{site: map[string]string{}, groupe: map[string]string{}, nbSite: map[string]int{}, nbGroup: map[string]int{}}
	rows, err := c.db.QueryContext(ctx, `SELECT nom, site, groupe FROM machines WHERE statut != 'refusee'`)
	if err != nil {
		return p, err
	}
	defer func() { _ = rows.Close() }()
	per := perimetreDe(ctx)
	for rows.Next() {
		var nom, site, groupe string
		if err := rows.Scan(&nom, &site, &groupe); err != nil {
			return p, err
		}
		if per != nil && !per.voit(nom) {
			continue
		}
		p.noms = append(p.noms, nom)
		if site != "" {
			p.site[nom] = site
			p.nbSite[site]++
		}
		if groupe != "" {
			p.groupe[nom] = groupe
			p.nbGroup[groupe]++
		}
	}
	if err := rows.Err(); err != nil {
		return p, err
	}
	slices.SortFunc(p.noms, comparerNoms)
	return p, nil
}

func comparerNoms(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) }

// deplier : « site:X » et « groupe:Y » remplacés par leurs machines du
// moment (pages qui ne savent pas suivre le parc) ; « machine:N » → N.
func (p parcMachines) deplier(vals []string) []string {
	var out []string
	vu := map[string]bool{}
	ajouter := func(n string) {
		if !vu[n] {
			vu[n] = true
			out = append(out, n)
		}
	}
	for _, v := range vals {
		switch genre, nom, _ := strings.Cut(v, ":"); genre {
		case "site":
			for _, m := range p.noms {
				if p.site[m] == nom {
					ajouter(m)
				}
			}
		case "groupe":
			for _, m := range p.noms {
				if p.groupe[m] == nom {
					ajouter(m)
				}
			}
		case "machine":
			ajouter(nom)
		default:
			ajouter(v)
		}
	}
	return out
}

// puces : valeurs choisies en clair (« site lyon : 42 machines »).
func (c *Console) puces(q *req, vals []string) []puceMachine {
	var p parcMachines
	if slices.ContainsFunc(vals, func(v string) bool { return strings.HasPrefix(v, "site:") || strings.HasPrefix(v, "groupe:") }) {
		p, _ = c.parcChoix(q.r.Context())
	}
	out := make([]puceMachine, 0, len(vals))
	for _, v := range vals {
		x := puceMachine{Valeur: v, Texte: v}
		switch genre, nom, _ := strings.Cut(v, ":"); genre {
		case "site":
			x.Texte = accorderTexteL(q.l, q.Tf("site %s : %d machine(s)", nom, p.nbSite[nom]))
		case "groupe":
			x.Texte = accorderTexteL(q.l, q.Tf("groupe %s : %d machine(s)", nom, p.nbGroup[nom]))
		case "machine":
			x.Texte = nom
		}
		out = append(out, x)
	}
	return out
}

// --- Recherche : GET /data/machine-search -------------------------------------------------------

type machineTrouvee struct {
	Nom    string `json:"nom"`
	Site   string `json:"site,omitempty"`
	Groupe string `json:"groupe,omitempty"`
}

type compteListe struct {
	Nom string `json:"nom"`
	Nb  int    `json:"nb"`
}

type reponseMachines struct {
	Machines []machineTrouvee `json:"machines"`
	Total    int              `json:"total"` // machines qui correspondent (toutes)
	Parc     int              `json:"parc"`  // machines du parc
	Sites    []compteListe    `json:"sites"`
	Groupes  []compteListe    `json:"groupes"`
}

// rechercheMachines (admin) : machines dont le nom contient q (sans
// différence de casse), du site et du groupe choisis ; 50 au plus, triées.
func (c *Console) rechercheMachines(q *req) {
	v := q.r.URL.Query()
	cherche := strings.ToLower(strings.TrimSpace(v.Get("q")))
	site, groupe := v.Get("site"), v.Get("groupe")
	rep := reponseMachines{Machines: []machineTrouvee{}, Sites: []compteListe{}, Groupes: []compteListe{}}
	if p, err := c.parcChoix(q.r.Context()); err == nil {
		rep.Parc = len(p.noms)
		for _, m := range p.noms {
			if (site != "" && p.site[m] != site) || (groupe != "" && p.groupe[m] != groupe) ||
				(cherche != "" && !strings.Contains(strings.ToLower(m), cherche)) {
				continue
			}
			rep.Total++
			if len(rep.Machines) < resultatsMax {
				rep.Machines = append(rep.Machines, machineTrouvee{m, p.site[m], p.groupe[m]})
			}
		}
		for _, s := range slices.SortedFunc(maps.Keys(p.nbSite), comparerNoms) {
			rep.Sites = append(rep.Sites, compteListe{s, p.nbSite[s]})
		}
		for _, g := range slices.SortedFunc(maps.Keys(p.nbGroup), comparerNoms) {
			rep.Groupes = append(rep.Groupes, compteListe{g, p.nbGroup[g]})
		}
	}
	q.w.Header().Set("Content-Type", "application/json; charset=utf-8")
	q.w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(q.w).Encode(rep)
}
