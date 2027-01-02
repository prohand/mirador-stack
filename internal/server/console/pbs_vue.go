// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Bloc « Proxmox Backup Server » de la fiche du PBS (SPEC § 198) :
// datastores (place) et, par groupe (vm/100, ct/105…), la dernière
// sauvegarde complète. Lu dans les séries envoyées par l'agent du PBS.
//
// Coût à l'ouverture (fiche d'une machine) : une requête instantanée sur
// les séries mirador_pbs_* de la machine ; une de plus, sur les noms des
// invités Proxmox, s'il y a des groupes vm/ct.

// Seuils d'état d'un groupe (mêmes que la règle SauvegardePBSAncienne).
const (
	pbsRetard     = 36 * time.Hour
	pbsAbandonne  = 8 * 24 * time.Hour
	maxGroupesVue = 500
)

type vuePBS struct {
	Datastores []datastorePBS
	NbRetard   int // groupes en retard (pastille)
}

type datastorePBS struct {
	Nom            string
	Utilise, Total string
	Pct            int
	Classe         string // ok, attention, erreur (jauge)
	S3             bool   // stockage S3 : la place est celle du cache local (retour du 17/12)
	Groupes        []groupePBSVue
	NbGroupes      int
	Tronque        bool
}

type groupePBSVue struct {
	NS, Groupe, Nom string // Nom : commentaire du groupe ou nom de l'invité
	Derniere        time.Time
	Nombre          int
	Classe, Etat    string
	tri             int
}

// tailleGrande : comme tailleLisible, en To au-delà de 1 Tio.
func tailleGrande(n float64) string {
	if n >= 1<<40 {
		return virgule(fmt.Sprintf("%.1f To", n/(1<<40)))
	}
	return tailleLisible(int64(n))
}

// pbsDe : nil si la machine n'envoie rien de PBS.
func (c *Console) pbsDe(ctx context.Context, q *req, machine string) *vuePBS {
	if c.lecteur == nil {
		return nil
	}
	ech, err := c.instant(ctx, `{__name__=~"mirador_pbs_.+", instance=`+strconv.Quote(machine)+`}`, q.t)
	if err != nil || len(ech) == 0 {
		return nil
	}
	type cleG struct{ ds, ns, g string }
	ds := map[string]*datastorePBS{}
	groupes := map[cleG]*groupePBSVue{}
	total, libre := map[string]float64{}, map[string]float64{}
	lireDS := func(nom string) *datastorePBS {
		if ds[nom] == nil {
			ds[nom] = &datastorePBS{Nom: nom}
		}
		return ds[nom]
	}
	lireG := func(e alertes.Echantillon) *groupePBSVue {
		k := cleG{e.Etiquettes.Get("datastore"), e.Etiquettes.Get("ns"), e.Etiquettes.Get("groupe")}
		lireDS(k.ds)
		if groupes[k] == nil {
			if len(groupes) >= maxGroupesVue {
				lireDS(k.ds).Tronque = true // dit sur la page
				return &groupePBSVue{}
			}
			groupes[k] = &groupePBSVue{NS: k.ns, Groupe: k.g}
		}
		return groupes[k]
	}
	for _, e := range ech {
		nomDS := e.Etiquettes.Get("datastore")
		if nomDS == "" || math.IsNaN(e.Valeur) {
			continue
		}
		switch e.Etiquettes.Get("__name__") {
		case "mirador_pbs_datastore_octets":
			if e.Etiquettes.Get("type") == "total" {
				total[nomDS] = e.Valeur
			} else {
				libre[nomDS] = e.Valeur
			}
			lireDS(nomDS)
		case "mirador_pbs_datastore_groupes":
			lireDS(nomDS).NbGroupes = int(e.Valeur)
		case "mirador_pbs_datastore_tronque":
			lireDS(nomDS).Tronque = true
		case "mirador_pbs_datastore_s3":
			lireDS(nomDS).S3 = true
		case "mirador_pbs_groupe_derniere_timestamp_seconds":
			lireG(e).Derniere = time.Unix(int64(e.Valeur), 0)
		case "mirador_pbs_groupe_instantanes":
			lireG(e).Nombre = int(e.Valeur)
		case "mirador_pbs_groupe_info":
			lireG(e).Nom = e.Etiquettes.Get("notes")
		}
	}
	// Noms des invités Proxmox (vm/100 → « web ») quand le groupe n'a pas
	// de commentaire ; seulement si l'identifiant est unique dans le parc.
	noms := map[string]string{}
	if ech, err := c.instantParc(ctx, `max by (id, type, nom) (mirador_pve_invite_info)`, q.t); err == nil {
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
	}
	v := &vuePBS{}
	for k, g := range groupes {
		if g.Nom == "" {
			g.Nom = noms[g.Groupe]
		}
		age := q.t.Sub(g.Derniere)
		switch {
		case g.Derniere.IsZero():
			g.Classe, g.Etat, g.tri = "attention", "aucune sauvegarde complète", 1
		case age > pbsAbandonne:
			g.Classe, g.Etat, g.tri = "", "ancienne (groupe abandonné ?)", 2
		case age > pbsRetard:
			g.Classe, g.Etat, g.tri = "attention", "en retard", 0
			v.NbRetard++
		default:
			g.Classe, g.Etat, g.tri = "ok", "OK", 3
		}
		d := ds[k.ds]
		d.Groupes = append(d.Groupes, *g)
	}
	for nom, d := range ds {
		if t := total[nom]; t > 0 {
			u := t - libre[nom]
			d.Total, d.Utilise = q.V(tailleGrande(t)), q.V(tailleGrande(u))
			d.Pct = int(math.Round(100 * u / t))
			switch {
			case d.S3:
				d.Classe = "" // cache vidé par PBS : jamais en rouge
			case d.Pct >= 90:
				d.Classe = "erreur"
			case d.Pct >= 80:
				d.Classe = "attention"
			default:
				d.Classe = "ok"
			}
		}
		sort.Slice(d.Groupes, func(i, j int) bool {
			a, b := d.Groupes[i], d.Groupes[j]
			if a.tri != b.tri {
				return a.tri < b.tri
			}
			if a.NS != b.NS {
				return a.NS < b.NS
			}
			return compareGroupes(a.Groupe, b.Groupe) < 0
		})
		v.Datastores = append(v.Datastores, *d)
	}
	sort.Slice(v.Datastores, func(i, j int) bool { return v.Datastores[i].Nom < v.Datastores[j].Nom })
	return v
}

// compareGroupes : « vm/9 » avant « vm/100 » (numéros comparés en nombre).
func compareGroupes(a, b string) int {
	ta, ia, _ := strings.Cut(a, "/")
	tb, ib, _ := strings.Cut(b, "/")
	if ta != tb {
		return strings.Compare(ta, tb)
	}
	na, ea := strconv.Atoi(ia)
	nb, eb := strconv.Atoi(ib)
	if ea == nil && eb == nil {
		return na - nb
	}
	return strings.Compare(ia, ib)
}
