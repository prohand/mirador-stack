// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"slices"
	"sort"
	"strings"
	"time"

	"mirador-stack/internal/server/taches"
)

// Dernière copie par VM ou machine (SPEC § 236.10, retour du 17/12) :
// « quand ma VM X a-t-elle été sauvegardée, et où ? ». Lu dans ce qui est
// déjà là, au moment où l'on ouvre la page :
//   - les groupes des datastores Proxmox Backup Server (vm/100, ct/105,
//     host/nom), un par datastore : autant de copies ;
//   - les VM des sauvegardes Proxmox VE (vzdump) : copie vers un stockage
//     qui n'est pas un PBS suivi (NFS, disque local…), et dernier essai
//     en échec.
//
// Coût : deux requêtes instantanées (groupes PBS, noms des invités) ; les
// tâches sont déjà lues pour la page.

// maxCopiesVue : lignes montrées au plus (la recherche réduit la liste).
const maxCopiesVue = 300

// copieVM : une VM, un conteneur ou une machine, et ses copies.
type copieVM struct {
	Groupe, Nom string    // « vm/100 », « web »
	Derniere    time.Time // copie complète la plus récente (zéro : aucune)
	Ou          []string  // « pbs1 / store1 », « nfs (pve1) »
	EchecLe     time.Time // dernier essai en échec, plus récent que la copie
	Etat        string
	Classe      string
	tri         int
	// parPBS : copie la plus récente de chaque serveur PBS. Un serveur en
	// retard se voit, même si un autre annonce une copie récente (§ 319).
	parPBS map[string]time.Time
	lieux  []lieuDate // endroits et date de leur copie (SPEC § 497)
}

// lieuDate : la copie gardée à un endroit ; le zéro : pas de copie complète.
type lieuDate struct {
	cle, nom, machine string // machine : celle qui garde la copie, ou qui l'envoie
	le                time.Time
}

// noterLieu : la copie la plus récente de chaque endroit.
func (c *copieVM) noterLieu(cle, nom, machine string, le time.Time) {
	for i := range c.lieux {
		if c.lieux[i].cle == cle {
			if le.After(c.lieux[i].le) {
				c.lieux[i].le = le
			}
			return
		}
	}
	c.lieux = append(c.lieux, lieuDate{cle, nom, machine, le})
}

// copieAncienne : rang des lignes « ancienne (supprimée ?) ».
const copieAncienne = 3

// pbsEnRetard : un des serveurs PBS qui gardent ce groupe est en retard.
func (c *copieVM) pbsEnRetard(t time.Time) bool {
	for _, d := range c.parPBS {
		if age := t.Sub(d); age > pbsRetard && age <= pbsAbandonne {
			return true
		}
	}
	return false
}

// NbCopies : nombre d'endroits où la VM a une copie.
func (c copieVM) NbCopies() int { return len(c.Ou) }

// copiesSauv : une ligne par VM ou machine, problèmes d'abord.
func (c *Console) copiesSauv(ctx context.Context, q *req, det map[string]*taches.Detectee) []copieVM {
	par := map[string]*copieVM{}
	ligne := func(groupe, nom string) *copieVM {
		k := groupe + "|" + strings.ToLower(nom)
		if par[k] == nil {
			par[k] = &copieVM{Groupe: groupe, Nom: nom}
		}
		return par[k]
	}
	noms := c.nomsInvites(ctx, q)
	// Groupes PBS : dernier instantané complet et commentaire.
	if ech, err := c.instantParc(ctx, `mirador_pbs_groupe_derniere_timestamp_seconds or on (instance, datastore, ns, groupe) mirador_pbs_groupe_instantanes * 0`, q.t); err == nil {
		notes := map[string]string{}
		if ei, err := c.instantParc(ctx, `mirador_pbs_groupe_info`, q.t); err == nil {
			for _, e := range ei {
				notes[e.Etiquettes.Get("instance")+"|"+e.Etiquettes.Get("datastore")+"|"+e.Etiquettes.Get("ns")+"|"+e.Etiquettes.Get("groupe")] = e.Etiquettes.Get("notes")
			}
		}
		for _, e := range ech {
			m, ds, ns, g := e.Etiquettes.Get("instance"), e.Etiquettes.Get("datastore"), e.Etiquettes.Get("ns"), e.Etiquettes.Get("groupe")
			if g == "" {
				continue
			}
			nom := notes[m+"|"+ds+"|"+ns+"|"+g]
			if nom == "" {
				nom = noms[g]
			}
			if t, id, _ := strings.Cut(g, "/"); t == "host" && nom == "" {
				nom = id
			}
			// Même groupe, commentaire dans un datastore et pas dans l'autre :
			// une seule ligne.
			l := chercherCopie(par, g, nom)
			if l == nil {
				l = ligne(g, nom)
			}
			ou := m + " / " + ds
			if ns != "" {
				ou += " (" + ns + ")"
			}
			if !slices.Contains(l.Ou, ou) {
				l.Ou = append(l.Ou, ou)
			}
			l.noterLieu(cleLieuPBS(m, ds), m+" / "+ds, m, time.Time{})
			if e.Valeur > 0 {
				t := time.Unix(int64(e.Valeur), 0)
				if t.After(q.t.Add(time.Hour)) {
					continue // date dans le futur : fausse
				}
				l.noterLieu(cleLieuPBS(m, ds), "", m, t)
				if t.After(l.Derniere) {
					l.Derniere = t
				}
				if l.parPBS == nil {
					l.parPBS = map[string]time.Time{}
				}
				if t.After(l.parPBS[m]) {
					l.parPBS[m] = t
				}
			}
		}
	}
	// Sauvegardes Proxmox VE : VM sans groupe PBS (stockage NFS, local…),
	// et échec du dernier essai.
	versPBS := stockagesPBS(par, noms, det)
	for _, x := range det {
		if x.Source != "pve" || !strings.HasPrefix(x.Nom, "vzdump") || x.Releve.Fin.IsZero() {
			continue
		}
		for _, v := range x.Releve.VMs {
			g := "vm/" + v.ID
			if v.Type == "lxc" {
				g = "ct/" + v.ID
			}
			nom := v.Nom
			if nom == "" {
				nom = noms[g]
			}
			l := chercherCopie(par, g, nom)
			if l == nil {
				l = ligne(g, nom)
			}
			if !v.OK {
				if x.Releve.Fin.After(l.EchecLe) {
					l.EchecLe = x.Releve.Fin
				}
				continue
			}
			ou := x.Machine
			if x.Releve.Stockage != "" {
				ou = x.Releve.Stockage + " (" + x.Machine + ")"
			}
			// La VM a déjà une copie dans un PBS suivi : ce vzdump va souvent
			// vers ce PBS, la date du groupe fait foi. Vers un autre
			// stockage, c'est un second endroit (SPEC § 497).
			if estPBSConnu(l.Ou) {
				if x.Releve.Stockage != "" && !versPBS[x.Releve.Stockage] {
					l.noterLieu(cleLieuPVE(x.Machine, x.Releve.Stockage), ou, x.Machine, x.Releve.Fin)
				}
				continue
			}
			if !slices.Contains(l.Ou, ou) {
				l.Ou = append(l.Ou, ou)
			}
			l.noterLieu(cleLieuPVE(x.Machine, x.Releve.Stockage), ou, x.Machine, x.Releve.Fin)
			if x.Releve.Fin.After(l.Derniere) {
				l.Derniere = x.Releve.Fin
			}
		}
	}
	out := make([]copieVM, 0, len(par))
	for _, l := range par {
		age := q.t.Sub(l.Derniere)
		switch {
		case !l.EchecLe.IsZero() && l.EchecLe.After(l.Derniere):
			l.Classe, l.Etat, l.tri = "erreur", "dernier essai en échec", 0
		case l.Derniere.IsZero():
			l.Classe, l.Etat, l.tri = "attention", "aucune copie complète", 1
		case age > pbsAbandonne:
			l.Classe, l.Etat, l.tri = "", "ancienne (supprimée ?)", copieAncienne
		case age > pbsRetard:
			l.Classe, l.Etat, l.tri = "attention", "en retard", 2
		case l.pbsEnRetard(q.t):
			l.Classe, l.Etat, l.tri = "attention", "en retard sur un serveur", 2
		default:
			l.Classe, l.Etat, l.tri = "ok", "OK", 4
		}
		sort.Strings(l.Ou)
		out = append(out, *l)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].tri != out[j].tri {
			return out[i].tri < out[j].tri
		}
		if a, b := premierTexte(out[i].Nom, out[i].Groupe), premierTexte(out[j].Nom, out[j].Groupe); a != b {
			return comparerNaturel(a, b) < 0
		}
		return comparerNaturel(out[i].Groupe, out[j].Groupe) < 0
	})
	return out
}

// chercherCopie : la ligne d'un groupe, quel que soit le nom (un groupe PBS
// sans commentaire et une VM vzdump nommée sont la même).
func chercherCopie(par map[string]*copieVM, groupe, nom string) *copieVM {
	if l := par[groupe+"|"+strings.ToLower(nom)]; l != nil {
		return l
	}
	var trouve *copieVM
	for _, l := range par {
		if l.Groupe == groupe && (l.Nom == "" || nom == "" || strings.EqualFold(l.Nom, nom)) {
			if trouve != nil {
				return nil // ambigu : deux VM du même numéro
			}
			trouve = l
		}
	}
	if trouve != nil && trouve.Nom == "" {
		trouve.Nom = nom
	}
	return trouve
}

// stockagesPBS : stockages Proxmox VE qui sont en fait un PBS suivi. Proxmox ne
// dit pas la sorte du stockage : la copie arrivée dans un PBS pendant la tâche
// la trahit. Une tâche sans heure de début : dans le doute, un PBS.
func stockagesPBS(par map[string]*copieVM, noms map[string]string, det map[string]*taches.Detectee) map[string]bool {
	out := map[string]bool{}
	const marge = 5 * time.Minute // horloges pas tout à fait pareilles
	for _, x := range det {
		if x.Source != "pve" || x.Releve.Stockage == "" || out[x.Releve.Stockage] {
			continue
		}
		if x.Releve.Debut.IsZero() {
			out[x.Releve.Stockage] = true
			continue
		}
		for _, v := range x.Releve.VMs {
			g := "vm/" + v.ID
			if v.Type == "lxc" {
				g = "ct/" + v.ID
			}
			l := chercherCopie(par, g, premierTexte(v.Nom, noms[g]))
			if l == nil {
				continue
			}
			for _, t := range l.parPBS {
				if !t.Before(x.Releve.Debut.Add(-marge)) && !t.After(x.Releve.Fin.Add(marge)) {
					out[x.Releve.Stockage] = true
				}
			}
		}
	}
	return out
}

// estPBSConnu : la VM a déjà une copie dans un datastore PBS suivi (« hôte /
// datastore ») : la sauvegarde vzdump vers ce PBS n'en est pas une autre.
func estPBSConnu(ou []string) bool {
	for _, o := range ou {
		if strings.Contains(o, " / ") {
			return true
		}
	}
	return false
}

// nomsInvites : « vm/100 » → nom de l'invité Proxmox, si le numéro est
// unique dans le parc (même règle que la fiche PBS).
func (c *Console) nomsInvites(ctx context.Context, q *req) map[string]string {
	noms := map[string]string{}
	ech, err := c.instantParc(ctx, `max by (id, type, nom) (mirador_pve_invite_info)`, q.t)
	if err != nil {
		return noms
	}
	vus := map[string]int{}
	for _, e := range ech {
		typ := "vm"
		if e.Etiquettes.Get("type") == "lxc" {
			typ = "ct"
		}
		k := typ + "/" + e.Etiquettes.Get("id")
		vus[k]++
		noms[k] = e.Etiquettes.Get("nom")
	}
	for k, n := range vus {
		if n > 1 {
			delete(noms, k)
		}
	}
	return noms
}
