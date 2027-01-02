// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/server/taches"
)

// Copie hors du site (SPEC § 497), onglet de Sauvegardes : chaque VM ou
// machine a-t-elle une copie ailleurs, et de quand date-t-elle ?
//
// Un endroit est « ailleurs » si l'administrateur l'a dit, sinon si le
// serveur qui le garde est sur un autre site que la machine sauvegardée
// (sites de mirador). Site inconnu, ou stockage S3 (il peut être dans la même
// pièce) : jamais « ailleurs » sans que l'administrateur le dise.

const (
	lieuAilleurs  = "ailleurs"
	lieuSurPlace  = "surplace"
	horsSiteVieux = 8 * 24 * time.Hour // une copie par semaine suffit
	maxHorsSite   = 300
)

type ligneHorsSite struct {
	Groupe, Nom string
	SurPlace    int      // endroits sur place
	Ou          []string // endroits ailleurs
	Le          time.Time
	Classe      string
	Etat        string
}

// lieuCopie : un endroit qui garde des copies.
type lieuCopie struct {
	Cle, Nom   string
	S3         bool
	Choix      string // choix de l'administrateur ; "" : d'après les sites
	Nb, Dehors int    // copies, et combien sont ailleurs
}

type vueHorsSite struct {
	Lignes []ligneHorsSite // sans copie d'abord
	Lieux  []lieuCopie
	Active bool // au moins une copie ailleurs : avant, rien n'est compté
	Total  int
	Sans   int
	Vieux  int
}

func (v vueHorsSite) AVoir() int { return v.Sans + v.Vieux }
func (v vueHorsSite) OK() int    { return v.Total - v.AVoir() }
func (v vueHorsSite) Plus() int  { return v.Total - len(v.Lignes) }

// horsSite : d'après les copies par VM et les sauvegardes suivies des
// machines (restic, borg…), déjà lues pour la page.
func (c *Console) horsSite(ctx context.Context, copies []copieVM, suivies []ligneSauv, hist map[string][]taches.Execution, stockages []stockageSauv,
	cv reglageCouverture, sites map[string]string, t time.Time) vueHorsSite {
	noeuds := c.noeudsInvites(ctx, t)
	siteDe := map[string]string{}
	for nom, s := range sites {
		siteDe[strings.ToLower(nom)] = s
	}
	var ls []copieVM
	parNom := map[string][]int{}
	for _, x := range copies {
		if x.tri == copieAncienne {
			continue // VM sans doute supprimée
		}
		parNom[strings.ToLower(x.Nom)] = append(parNom[strings.ToLower(x.Nom)], len(ls))
		ls = append(ls, x)
	}
	// Sauvegarde faite par la machine elle-même : ajoutée à la VM du même
	// nom, sinon sur sa propre ligne.
	for _, s := range suivies {
		if s.Tache == nil || s.Machine == "" || s.Tache.T.Source == "pve" || s.Tache.T.Source == "pbs" {
			continue
		}
		k := strings.ToLower(s.Machine)
		if len(parNom[k]) != 1 {
			parNom[k] = []int{len(ls)}
			ls = append(ls, copieVM{Nom: s.Machine})
		}
		x := &ls[parNom[k][0]]
		x.lieux = slices.Clone(x.lieux)
		l := lieuDate{cle: s.Tache.T.Cle, nom: s.Nom + " (" + s.Machine + ")", machine: s.Machine}
		for _, e := range avecDerniere(hist[s.Tache.T.Cle], s.Tache.T.Releve) {
			if e.Code == 0 && e.Fin.After(l.le) {
				l.le = e.Fin
			}
		}
		x.lieux = append(x.lieux, l)
	}

	s3 := map[string]bool{}
	for _, s := range stockages {
		s3[cleLieuPBS(s.Machine, s.Nom)] = s.S3
	}
	v := vueHorsSite{Total: len(ls)}
	lieux := map[string]*lieuCopie{}
	for _, x := range ls {
		l := ligneHorsSite{Groupe: x.Groupe, Nom: x.Nom}
		chez := sitesOrigine(x, noeuds, siteDe)
		for _, e := range x.lieux {
			lieu := lieux[e.cle]
			if lieu == nil {
				lieu = &lieuCopie{Cle: e.cle, Nom: e.nom, S3: s3[e.cle], Choix: cv.Lieux[e.cle]}
				lieux[e.cle] = lieu
			}
			lieu.Nb++
			dehors := lieu.Choix == lieuAilleurs
			if s := siteDe[strings.ToLower(e.machine)]; lieu.Choix == "" && !lieu.S3 && s != "" && len(chez) > 0 {
				dehors = !chez[s]
			}
			if !dehors {
				l.SurPlace++
				continue
			}
			lieu.Dehors++
			l.Ou = append(l.Ou, e.nom)
			if e.le.After(l.Le) {
				l.Le = e.le
			}
		}
		switch {
		case len(l.Ou) == 0:
			l.Classe, l.Etat = "attention", "aucune copie ailleurs"
			v.Sans++
		case l.Le.IsZero():
			l.Classe, l.Etat = "attention", "pas de copie réussie ailleurs"
			v.Vieux++
		case t.Sub(l.Le) > horsSiteVieux:
			l.Classe, l.Etat = "attention", "copie ailleurs ancienne"
			v.Vieux++
		default:
			l.Classe, l.Etat = "ok", "OK"
		}
		v.Active = v.Active || len(l.Ou) > 0
		v.Lignes = append(v.Lignes, l)
	}
	slices.SortStableFunc(v.Lignes, func(a, b ligneHorsSite) int {
		rang := func(l ligneHorsSite) int { return b2i(len(l.Ou) > 0) + b2i(l.Classe == "ok") }
		return cmp.Or(rang(a)-rang(b), comparerNaturel(premierTexte(a.Nom, a.Groupe), premierTexte(b.Nom, b.Groupe)), comparerNaturel(a.Groupe, b.Groupe))
	})
	v.Lignes = v.Lignes[:min(len(v.Lignes), maxHorsSite)]
	for _, l := range lieux {
		v.Lieux = append(v.Lieux, *l)
	}
	slices.SortFunc(v.Lieux, func(a, b lieuCopie) int {
		return cmp.Or(comparerNaturel(a.Nom, b.Nom), cmp.Compare(a.Cle, b.Cle))
	})
	if !v.Active {
		v.Sans, v.Vieux = 0, 0
	}
	return v
}

// sitesOrigine : sites où tourne la VM ou la machine. Un numéro de VM peut
// exister sur plusieurs clusters : le nom départage, sinon tous les sites
// comptent (au pire, une copie ailleurs n'est pas reconnue).
func sitesOrigine(x copieVM, noeuds map[string][][2]string, siteDe map[string]string) map[string]bool {
	out := map[string]bool{}
	ajouter := func(machine string) {
		if s := siteDe[strings.ToLower(machine)]; s != "" {
			out[s] = true
		}
	}
	if x.Groupe == "" {
		ajouter(x.Nom)
		return out
	}
	if h, ok := strings.CutPrefix(x.Groupe, "host/"); ok {
		ajouter(h)
		return out
	}
	tous := noeuds[x.Groupe]
	memeNom := func(n [2]string) bool { return strings.EqualFold(n[1], x.Nom) }
	seul := x.Nom != "" && slices.ContainsFunc(tous, memeNom)
	for _, n := range tous {
		if !seul || memeNom(n) {
			ajouter(n[0])
		}
	}
	return out
}

// noeudsInvites : « vm/100 » → nœuds Proxmox qui l'ont, et son nom.
func (c *Console) noeudsInvites(ctx context.Context, t time.Time) map[string][][2]string {
	out := map[string][][2]string{}
	ech, err := c.instantParc(ctx, `max by (instance, id, type, nom) (mirador_pve_invite_info)`, t)
	c.lectureRatee(ctx, "copie hors du site", err)
	for _, e := range ech {
		k := "vm/" + e.Etiquettes.Get("id")
		if e.Etiquettes.Get("type") == "lxc" {
			k = "ct/" + e.Etiquettes.Get("id")
		}
		out[k] = append(out[k], [2]string{e.Etiquettes.Get("instance"), e.Etiquettes.Get("nom")})
	}
	return out
}

// Clés des endroits : « machine|… », pour suivre une machine renommée.
func cleLieuPBS(machine, datastore string) string { return taches.CleAgent(machine, "pbs", datastore) }
func cleLieuPVE(machine, stockage string) string {
	return taches.CleAgent(machine, "pve-stockage", stockage)
}

// postLieu : où se trouve un endroit (choix de l'administrateur).
func (c *Console) postLieu(q *req, f url.Values) (string, error) {
	cle, choix := f.Get("cle"), f.Get("lieu")
	if cle == "" || len(cle) > 600 || !slices.Contains([]string{"", lieuAilleurs, lieuSurPlace}, choix) {
		return "", errors.New("endroit inconnu")
	}
	cv, err := c.lireCouvertureSur(q.r.Context())
	if err != nil {
		return "", err
	}
	if delete(cv.Lieux, cle); choix != "" {
		cv.Lieux[cle] = choix
	}
	if err := c.ecrireCouverture(q.r.Context(), cv, q.qui(), q.t); err != nil {
		return "", err
	}
	_ = Auditer(q.r.Context(), c.db, q.qui(), "sauvegarde_lieu", strings.ReplaceAll(cle, "|", " "), "", choix, q.ip.String(), q.t)
	return "endroit enregistré", nil
}

func nomsSansHorsSite(v vueHorsSite) []string {
	var out []string
	if v.Active {
		for _, l := range v.Lignes {
			if l.Classe != "ok" {
				out = append(out, premierTexte(l.Nom, l.Groupe))
			}
		}
	}
	return out
}
