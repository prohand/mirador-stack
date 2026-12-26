// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// membres : même mise en page que pmxcfs (cfs_create_memberlist_msg).
const membres = `{
"nodename": "pve1",
"version": 7,
"cluster": { "name": "exemple", "version": 3, "nodes": 3, "quorate": 1 },
"nodelist": {
  "pve2": { "id": 2, "online": 1, "ip": "192.0.2.12"},
  "pve1": { "id": 1, "online": 1, "ip": "192.0.2.11"},
  "pve3": { "id": 3, "online": 0}
  }
}
`

const reglagesReplication = `local: 100-0
	target pve2
	rate 10
	schedule */15

local: 101-0
	disable
	target pve2

local: 101-1
	target pve3
	comment disable
local: 200-0
	target pve1

autre: 100-1
	target pve3
`

func preparerCluster(t testing.TB) func(chemin, contenu string) {
	t.Helper()
	d, f := dossierPVE, fichierReplication
	t.Cleanup(func() { dossierPVE, fichierReplication = d, f })
	dossierPVE = t.TempDir()
	fichierReplication = filepath.Join(dossierPVE, "etat.json")
	return func(chemin, contenu string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dossierPVE, chemin), []byte(contenu), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCluster(t *testing.T) {
	ecrire := preparerCluster(t)
	if c, err := lireCluster(); c != nil || err != nil {
		t.Fatalf("hors Proxmox : %+v %v", c, err)
	}
	ecrire(".members", "{\n\"nodename\": \"pve1\",\n\"version\": 2\n}\n")
	if c, err := lireCluster(); c != nil || err != nil {
		t.Fatalf("nœud seul : %+v %v", c, err)
	}
	ecrire(".members", membres)
	c, err := lireCluster()
	if err != nil || !reflect.DeepEqual(c, &ClusterPVE{Nom: "exemple", Noeud: "pve1", Quorum: true,
		Noeuds: []NoeudPVE{{"pve2", true}, {"pve3", false}}}) {
		t.Fatalf("%+v %v", c, err)
	}
	ecrire(".members", `{"nodename":"pve1","cluster":{"name":"a","quorate":0},"nodelist":{"<b>":{"online":1}}}`)
	if c, err := lireCluster(); err != nil || c.Quorum || len(c.Noeuds) != 0 {
		t.Fatalf("quorum perdu, nom refusé : %+v %v", c, err)
	}
	ecrire(".members", "{coupé")
	if _, err := lireCluster(); err == nil {
		t.Error("fichier abîmé accepté")
	}
}

func TestReplications(t *testing.T) {
	ecrire := preparerCluster(t)
	ici := []Invite{{ID: "100"}, {ID: "101"}}
	if l, err := lireReplications(ici); l != nil || err != nil {
		t.Fatalf("rien de réglé : %v %v", l, err)
	}
	ecrire("replication.cfg", reglagesReplication)
	// Jamais lancée : pas d'échec, pas de date. Désactivée, d'un autre nœud
	// ou d'un autre genre : écartées.
	l, err := lireReplications(ici)
	if err != nil || !reflect.DeepEqual(l, []ReplicationPVE{{ID: "100", Cible: "pve2"}, {ID: "101", Cible: "pve3"}}) {
		t.Fatalf("%+v %v", l, err)
	}
	ecrire("etat.json", `{"100":{"local/pve2":{"last_iteration":1766750400,"last_try":1766750401,"last_sync":1766746800,"fail_count":3,"error":"command 'x' failed","duration":2.5,"storeid_list":["local-zfs"]}}}`)
	if l, err = lireReplications(ici); err != nil || l[0].Echecs != 3 || l[0].Derniere.Unix() != 1766746800 || l[1].Echecs != 0 {
		t.Fatalf("%+v %v", l, err)
	}
	ecrire("etat.json", "[]")
	if _, err := lireReplications(ici); err == nil {
		t.Error("état abîmé accepté : passerait pour « aucun échec »")
	}
}

// Une lecture ratée efface l'ancien état au lieu de le garder.
func TestMesurerClusterOublie(t *testing.T) {
	ecrire := preparerCluster(t)
	ecrire(".members", membres)
	r := &Resultat{Proxmox: &Proxmox{Noeud: "pve1"}}
	if errs := mesurerCluster(r, time.Now()); len(errs) > 0 || r.Cluster == nil {
		t.Fatal(errs, r.Cluster)
	}
	ecrire(".members", "{")
	if errs := mesurerCluster(r, time.Now()); len(errs) != 1 || r.Cluster != nil {
		t.Error("ancien état gardé après une lecture ratée")
	}
}

func FuzzCluster(f *testing.F) {
	f.Add(membres, reglagesReplication, `{"100":{"local/pve2":{"fail_count":1}}}`)
	f.Fuzz(func(t *testing.T, m, conf, etat string) {
		ecrire := preparerCluster(t)
		ecrire(".members", m)
		ecrire("replication.cfg", conf)
		ecrire("etat.json", etat)
		if c, _ := lireCluster(); c != nil && len(c.Noeuds) > maxNoeudsPVE {
			t.Error("liste pas bornée")
		}
		l, _ := lireReplications([]Invite{{ID: "100"}})
		for _, x := range l {
			if !reNoeudPVE.MatchString(x.Cible) || x.Echecs < 0 {
				t.Errorf("%+v", x)
			}
		}
	})
}

func BenchmarkCluster(b *testing.B) {
	ecrire := preparerCluster(b)
	ecrire(".members", membres)
	ecrire("replication.cfg", reglagesReplication)
	r := &Resultat{Proxmox: &Proxmox{Invites: []Invite{{ID: "100"}}}}
	for b.Loop() {
		mesurerCluster(r, time.Now())
	}
}
