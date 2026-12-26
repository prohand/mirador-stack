// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Cluster Proxmox VE (SPEC § 408) : quorum, nœuds et réplications.
//
// Lecture seule de trois fichiers, chemins FIGÉS, sans lancer pvecm ni pvesr :
//   - /etc/pve/.members : écrit par Proxmox lui-même ; nom du cluster, quorum,
//     nœuds en ligne ou non (sans la partie « cluster » sur un nœud seul) ;
//   - /etc/pve/replication.cfg : réplications réglées, et celles désactivées ;
//   - pve-replication-state.json : essais ratés et dernière copie réussie des
//     invités de CE nœud.
//
// Relu aussi pendant le passage léger (disques des VM, toutes les 5 min).

// fichierReplication : remplacé dans les tests.
var fichierReplication = "/var/lib/pve-manager/pve-replication-state.json"

// ClusterPVE : ce que ce nœud voit de son cluster.
type ClusterPVE struct {
	Nom    string     `json:"nom"`
	Noeud  string     `json:"noeud"` // ce nœud
	Quorum bool       `json:"quorum"`
	Noeuds []NoeudPVE `json:"noeuds"` // les autres nœuds
}

// NoeudPVE : un autre nœud du cluster.
type NoeudPVE struct {
	Nom     string `json:"nom"`
	EnLigne bool   `json:"en_ligne"`
}

// ReplicationPVE : copie d'un invité vers un autre nœud.
type ReplicationPVE struct {
	ID       string    `json:"id"` // invité
	Cible    string    `json:"cible"`
	Echecs   int       `json:"echecs,omitempty"`   // essais ratés à la suite
	Derniere time.Time `json:"derniere,omitempty"` // dernière copie réussie
}

const (
	maxNoeudsPVE       = 64
	maxReplications    = 500
	tailleMaxMembres   = 256 << 10
	tailleMaxReplicat  = 1 << 20
	maxEchecsReplicate = 1_000_000
)

// lireCluster : nil, nil hors Proxmox ou sur un nœud seul.
func lireCluster() (*ClusterPVE, error) {
	brut, err := lireBorne(filepath.Join(dossierPVE, ".members"), tailleMaxMembres)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m struct {
		Noeud   string `json:"nodename"`
		Cluster *struct {
			Nom    string `json:"name"`
			Quorum int    `json:"quorate"`
		} `json:"cluster"`
		Liste map[string]struct {
			EnLigne int `json:"online"`
		} `json:"nodelist"`
	}
	if err := json.Unmarshal(brut, &m); err != nil {
		return nil, fmt.Errorf(".members illisible : %w", err)
	}
	if m.Cluster == nil {
		return nil, nil
	}
	if !reNoeudPVE.MatchString(m.Noeud) {
		return nil, errors.New(".members : nom de nœud inattendu")
	}
	c := &ClusterPVE{Noeud: m.Noeud, Quorum: m.Cluster.Quorum == 1, Noeuds: []NoeudPVE{}}
	if reNomPVE.MatchString(m.Cluster.Nom) {
		c.Nom = m.Cluster.Nom
	}
	for nom, n := range m.Liste {
		if nom != m.Noeud && reNoeudPVE.MatchString(nom) {
			c.Noeuds = append(c.Noeuds, NoeudPVE{Nom: nom, EnLigne: n.EnLigne == 1})
		}
	}
	sort.Slice(c.Noeuds, func(i, j int) bool { return c.Noeuds[i].Nom < c.Noeuds[j].Nom })
	if len(c.Noeuds) > maxNoeudsPVE {
		c.Noeuds = c.Noeuds[:maxNoeudsPVE]
	}
	return c, nil
}

// lireReplications : celles des invités de ce nœud, sans les désactivées.
func lireReplications(invites []Invite) ([]ReplicationPVE, error) {
	conf, err := lireBorne(filepath.Join(dossierPVE, "replication.cfg"), tailleMaxReplicat)
	if errors.Is(err, os.ErrNotExist) || err == nil && len(bytes.TrimSpace(conf)) == 0 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	etats := map[string]map[string]struct {
		Echecs   int64   `json:"fail_count"`
		Derniere float64 `json:"last_sync"`
	}{}
	brut, err := lireBorne(fichierReplication, tailleMaxReplicat)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if len(bytes.TrimSpace(brut)) > 0 { // absent ou vide : rien n'a encore tourné
		if err := json.Unmarshal(brut, &etats); err != nil {
			return nil, fmt.Errorf("état des réplications illisible : %w", err)
		}
	}
	ici := make(map[string]bool, len(invites))
	for i := range invites {
		ici[invites[i].ID] = true
	}
	var out []ReplicationPVE
	for _, r := range configReplications(conf) {
		if !ici[r.ID] {
			continue
		}
		if len(out) >= maxReplications {
			return out, errors.New("trop de réplications : liste tronquée")
		}
		e := etats[r.ID]["local/"+r.Cible]
		r.Echecs = int(min(max(e.Echecs, 0), maxEchecsReplicate))
		if e.Derniere > 0 && e.Derniere < 1e11 {
			r.Derniere = time.Unix(int64(e.Derniere), 0).UTC()
		}
		out = append(out, r)
	}
	return out, nil
}

// configReplications : « local: 100-0 », puis des lignes en retrait
// (« target pve2 », « disable »).
func configReplications(b []byte) (out []ReplicationPVE) {
	var cur *ReplicationPVE
	inactif := false
	finir := func() {
		if cur != nil && !inactif && reNoeudPVE.MatchString(cur.Cible) {
			out = append(out, *cur)
		}
		cur, inactif = nil, false
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		l := sc.Text()
		if strings.TrimSpace(l) == "" {
			finir()
			continue
		}
		if l[0] != ' ' && l[0] != '\t' {
			finir()
			if job, ok := strings.CutPrefix(l, "local:"); ok {
				if id, _, ok := strings.Cut(strings.TrimSpace(job), "-"); ok && reIDPVE.MatchString(id) {
					cur = &ReplicationPVE{ID: id}
				}
			}
			continue
		}
		if cur == nil {
			continue
		}
		cle, val, _ := strings.Cut(strings.TrimSpace(l), " ")
		switch cle {
		case "target":
			cur.Cible = strings.TrimSpace(val)
		case "disable":
			inactif = strings.TrimSpace(val) != "0"
		}
	}
	finir()
	return out
}

// mesurerCluster remplit la partie cluster du résultat. Une lecture ratée
// laisse la partie vide : pas de faux « tout va bien » avec de vieux états.
func mesurerCluster(r *Resultat, maintenant time.Time) (errs []error) {
	r.Cluster, r.Replications, r.ClusterLe = nil, nil, maintenant.UTC()
	if r.Proxmox == nil {
		return nil
	}
	c, err := lireCluster()
	if err != nil {
		errs = append(errs, fmt.Errorf("cluster Proxmox : %w", err))
	}
	l, err := lireReplications(r.Proxmox.Invites)
	if err != nil {
		errs = append(errs, fmt.Errorf("réplications Proxmox : %w", err))
	}
	r.Cluster, r.Replications = c, l
	return errs
}
