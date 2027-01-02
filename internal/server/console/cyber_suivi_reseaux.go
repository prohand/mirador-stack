// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"
)

// Suite d'un blocage (SPEC § 517) : un réseau bloqué depuis la carte des
// attaques est suivi 30 jours. Est-il revenu, avec d'autres adresses ? Les
// adresses bloquées passent-elles encore quelque part ? Compté avec les points
// de sécurité, pas à l'ouverture de la page.

const (
	cleReseauxSuivis  = "cyber.reseaux_bloques"
	dureeSuiviReseau  = 30 * unJour
	maxReseauxSuivis  = 20
	rythmeSuivi       = 55 * time.Minute // vu toutes les 10 minutes : une fois par heure
	machinesMontrees  = 3
	maxMachinesSuivis = 20
)

type reseauSuivi struct {
	Nom string   `json:"nom"`
	Le  int64    `json:"le"`  // dernier blocage
	IPs []string `json:"ips"` // adresses bloquées ce jour-là
	// Compté depuis le lendemain (les passages sont connus par jour), sur les
	// 7 derniers jours au plus.
	Vu        int64    `json:"vu,omitempty"` // dernier compte ; 0 : pas encore
	Passees   int      `json:"passees,omitempty"`
	ABloquer  int      `json:"a_bloquer,omitempty"` // pas dans la liste de blocage
	Pays      string   `json:"pays,omitempty"`      // d'où viennent la plupart d'entre elles
	Encore    int      `json:"encore,omitempty"`    // bloquées, et pourtant passées
	Machines  []string `json:"machines,omitempty"`  // par où
	Incomplet bool     `json:"incomplet,omitempty"` // trop de lignes : au moins ce nombre
}

func (r reseauSuivi) lendemain() int64 { return debutJour(time.Unix(r.Le, 0)) + 86400 }

func (c *Console) lireReseauxSuivis(ctx context.Context) (l []reseauSuivi, err error) {
	_, err = lireJSONReglage(ctx, c.db, cleReseauxSuivis, &l)
	return l, err
}

func (c *Console) ecrireReseauxSuivis(ctx context.Context, l []reseauSuivi, qui string, t time.Time) error {
	brut, err := json.Marshal(l)
	if err != nil {
		return err
	}
	return ecrireReglage(ctx, c.db, cleReseauxSuivis, string(brut), qui, t)
}

// suivreReseau : après un blocage confirmé depuis la carte. Le nom envoyé par
// la page doit être celui d'une des adresses. verrouBlocage est tenu.
func (c *Console) suivreReseau(q *req, nom string, ips []string) error {
	noms := c.reseauxDe(ips)
	ips = slices.DeleteFunc(slices.Clone(ips), func(ip string) bool { return nom == "" || noms[ip].Nom != nom })
	if len(ips) == 0 {
		return nil
	}
	ctx := q.r.Context()
	l, err := c.lireReseauxSuivis(ctx)
	if err != nil {
		return err
	}
	l = slices.DeleteFunc(l, func(r reseauSuivi) bool {
		if r.Nom != nom {
			return false
		}
		if debutJour(time.Unix(r.Le, 0)) == debutJour(q.t) { // en deux fois le même jour : un seul blocage
			ips = append(ips, r.IPs...)
		}
		return true
	})
	slices.Sort(ips)
	l = append([]reseauSuivi{{Nom: strings.Clone(nom), Le: q.t.Unix(), IPs: slices.Compact(ips)}}, l...)
	return c.ecrireReseauxSuivis(ctx, l[:min(len(l), maxReseauxSuivis)], q.qui(), q.t)
}

func (c *Console) oublierReseau(q *req, nom string) error {
	l, err := c.lireReseauxSuivis(q.r.Context())
	if err != nil {
		return err
	}
	n := len(l)
	if l = slices.DeleteFunc(l, func(r reseauSuivi) bool { return r.Nom == nom }); len(l) == n {
		return errors.New("réseau déjà retiré du suivi")
	}
	return c.ecrireReseauxSuivis(q.r.Context(), l, q.qui(), q.t)
}

// tourReseauxSuivis : compte ce qui est passé depuis chaque blocage.
func (c *Console) tourReseauxSuivis(ctx context.Context, t time.Time) error {
	l, err := c.lireReseauxSuivis(ctx)
	if err != nil || len(l) == 0 {
		return err
	}
	auj := debutJour(t)
	debut, aCompter := auj+86400, false
	for _, r := range l {
		// Tous sont recomptés ensemble : la lecture part du plus ancien, même
		// s'il n'est pas encore à refaire (sinon il retombait à zéro).
		debut = min(debut, max(r.lendemain(), auj-(joursCompares-1)*86400))
		aCompter = aCompter || r.lendemain() <= auj && t.Sub(time.Unix(r.Vu, 0)) > rythmeSuivi
	}
	comptes := map[string]reseauSuivi{}
	if aCompter && c.etatReseaux().Prete {
		bloquees, err := c.listeBlocage(ctx, t)
		if err != nil {
			return err
		}
		if comptes = c.compterReseaux(ctx, l, bloquees, debut, t); comptes == nil {
			return nil // une lecture a manqué : les derniers chiffres restent
		}
	}
	// Relu : la page a pu en ajouter ou en retirer pendant le compte.
	c.verrouBlocage.Lock()
	defer c.verrouBlocage.Unlock()
	if l, err = c.lireReseauxSuivis(ctx); err != nil {
		return err
	}
	change := false
	for i, r := range l {
		if x, ok := comptes[r.Nom]; ok && x.Le == r.Le {
			x.IPs = r.IPs
			l[i], change = x, true
		}
	}
	n := len(l)
	l = slices.DeleteFunc(l, func(r reseauSuivi) bool { return t.Sub(time.Unix(r.Le, 0)) > dureeSuiviReseau })
	if !change && len(l) == n {
		return nil
	}
	return c.ecrireReseauxSuivis(ctx, l, "mirador", t)
}

func (c *Console) compterReseaux(ctx context.Context, l []reseauSuivi, bloquees listeCalculee, debut int64, t time.Time) map[string]reseauSuivi {
	type vue struct {
		adresseCyber
		dernier int64
		cibles  map[string]int64 // machine → dernier jour
	}
	ctx, lectures := suivreLectures(ctx)
	par := map[string]*vue{}
	complet := c.chaquePassage(ctx, time.Unix(debut, 0), t, func(p passage) {
		v := par[p.IP]
		if v == nil {
			v = &vue{cibles: map[string]int64{}}
			par[p.IP] = v
		}
		v.noter(p)
		if !p.PareFeu {
			v.dernier = max(v.dernier, p.Jour)
			if p.Cible != "" && (v.cibles[p.Cible] > 0 || len(v.cibles) < maxMachinesSuivis) {
				v.cibles[p.Cible] = max(v.cibles[p.Cible], p.Jour)
			}
		}
	})
	if ctx.Err() != nil || lectures.ratee.Load() {
		return nil
	}
	maps.DeleteFunc(par, func(_ string, v *vue) bool { return !v.Passe() })
	noms := c.reseauxDe(slices.Collect(maps.Keys(par)))
	out := map[string]reseauSuivi{}
	for _, r := range l {
		r.Vu, r.Passees, r.ABloquer, r.Encore, r.Pays, r.Machines, r.Incomplet = t.Unix(), 0, 0, 0, "", nil, !complet
		if r.lendemain() > debutJour(t) {
			r.Vu = 0 // bloqué aujourd'hui : rien à dire avant demain
		}
		pays, machines := map[string]int{}, map[string]int{}
		for ip, v := range par {
			if v.dernier < r.lendemain() || noms[ip].Nom != r.Nom {
				continue
			}
			r.Passees++
			if !bloquees.bloque(ip) {
				r.ABloquer++
				pays[paysDeTexte(c, ip)]++
			} else if slices.Contains(r.IPs, ip) {
				r.Encore++
				for m, jour := range v.cibles {
					if jour >= r.lendemain() {
						machines[m]++
					}
				}
			}
		}
		if x, _ := premiersNoms(pays); len(x) > 0 {
			r.Pays = x[0].Nom
		}
		r.Machines = slices.SortedFunc(maps.Keys(machines), func(a, b string) int {
			return cmp.Or(cmp.Compare(machines[b], machines[a]), cmp.Compare(a, b))
		})
		r.Machines = r.Machines[:min(len(r.Machines), machinesMontrees)]
		out[r.Nom] = r
	}
	return out
}

// ligneSuivi : une ligne de « Réseaux bloqués ».
type ligneSuivi struct {
	reseauSuivi
	Nb   int    // adresses bloquées
	Ou   string // machines
	Lien string // bloquer le reste
}

func (c *Console) reseauxSuivis(ctx context.Context) (out []ligneSuivi) {
	l, err := c.lireReseauxSuivis(ctx)
	c.lectureRatee(ctx, "cybersécurité : réseaux bloqués", err)
	for _, r := range l {
		x := ligneSuivi{reseauSuivi: r, Nb: len(r.IPs), Ou: strings.Join(r.Machines, ", ")}
		if r.ABloquer > 0 && r.Pays != "" {
			x.Lien = filtreAttaques{Semaine: true, Pays: r.Pays, Reseau: r.Nom}.lien("#bloquer")
		}
		out = append(out, x)
	}
	return out
}
