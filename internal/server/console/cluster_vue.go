// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"math"
	"sort"
	"strconv"
	"time"
)

// Bloc « Cluster Proxmox » de la fiche d'un nœud (SPEC § 408) : quorum,
// nœuds et réplications, vus par ce nœud.
//
// Coût : une requête instantanée à l'ouverture de la fiche, une de plus
// pour les noms des invités s'il y a des réplications.

type vueCluster struct {
	Nom          string
	Vu, Quorum   bool // Vu : ce nœud fait partie d'un cluster
	Noeuds       []noeudCluster
	Replications []replicationCluster
	NbProbleme   int // quorum perdu, nœuds hors ligne, réplications en échec
}

type noeudCluster struct {
	Nom          string
	Ici, EnLigne bool
}

type replicationCluster struct {
	ID, Nom, Cible string
	Derniere       time.Time // zéro : jamais réussie
	Echecs         int
}

// clusterDe : nil si la machine n'envoie rien d'un cluster.
func (c *Console) clusterDe(ctx context.Context, q *req, machine string) *vueCluster {
	if c.lecteur == nil {
		return nil
	}
	ici := `instance=` + strconv.Quote(machine)
	ech, err := c.instant(ctx, `{__name__=~"mirador_pve_(cluster_info|cluster_quorum|noeud_en_ligne|replication_.+)", `+ici+`}`, q.t)
	if err != nil || len(ech) == 0 {
		return nil
	}
	v := &vueCluster{}
	type cle struct{ id, cible string }
	repl := map[cle]*replicationCluster{}
	lire := func(id, cible string) *replicationCluster {
		k := cle{id, cible}
		if repl[k] == nil {
			repl[k] = &replicationCluster{ID: id, Cible: cible}
		}
		return repl[k]
	}
	for _, e := range ech {
		if math.IsNaN(e.Valeur) {
			continue
		}
		et := e.Etiquettes
		switch et.Get("__name__") {
		case "mirador_pve_cluster_info":
			v.Vu, v.Nom = true, et.Get("cluster")
			v.Noeuds = append(v.Noeuds, noeudCluster{Nom: et.Get("noeud"), Ici: true, EnLigne: true})
		case "mirador_pve_cluster_quorum":
			v.Quorum = e.Valeur == 1
		case "mirador_pve_noeud_en_ligne":
			v.Noeuds = append(v.Noeuds, noeudCluster{Nom: et.Get("noeud"), EnLigne: e.Valeur == 1})
		case "mirador_pve_replication_echecs":
			lire(et.Get("id"), et.Get("cible")).Echecs = int(e.Valeur)
		case "mirador_pve_replication_timestamp_seconds":
			lire(et.Get("id"), et.Get("cible")).Derniere = time.Unix(int64(e.Valeur), 0)
		}
	}
	if v.Vu && !v.Quorum {
		v.NbProbleme++
	}
	for _, n := range v.Noeuds {
		if !n.EnLigne {
			v.NbProbleme++
		}
	}
	noms := map[string]string{}
	if len(repl) > 0 {
		if ech, err := c.instant(ctx, `max by (id, nom) (mirador_pve_invite_info{`+ici+`})`, q.t); err == nil {
			for _, e := range ech {
				noms[e.Etiquettes.Get("id")] = e.Etiquettes.Get("nom")
			}
		}
	}
	for _, r := range repl {
		r.Nom = noms[r.ID]
		if r.Echecs > 0 {
			v.NbProbleme++
		}
		v.Replications = append(v.Replications, *r)
	}
	sort.Slice(v.Noeuds, func(i, j int) bool { return v.Noeuds[i].Nom < v.Noeuds[j].Nom })
	// En échec d'abord, puis par numéro d'invité.
	sort.Slice(v.Replications, func(i, j int) bool {
		a, b := v.Replications[i], v.Replications[j]
		if (a.Echecs > 0) != (b.Echecs > 0) {
			return a.Echecs > 0
		}
		if a.ID != b.ID {
			return compareGroupes("vm/"+a.ID, "vm/"+b.ID) < 0
		}
		return a.Cible < b.Cible
	})
	return v
}
