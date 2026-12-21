// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Datastores PBS (SPEC § 198) : configuration, groupes (espaces de noms
// compris), dernier instantané complet, notes, liens jamais suivis.
func TestDatastoresPBS(t *testing.T) {
	d := t.TempDir()
	store := filepath.Join(d, "store1")
	fichier := func(chemin, contenu string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(chemin), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(chemin, []byte(contenu), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	instantane := func(groupe, date string, complet bool) {
		t.Helper()
		dir := filepath.Join(store, groupe, date)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		if complet {
			fichier(filepath.Join(dir, "index.json.blob"), "x")
		}
	}
	instantane("vm/100", "2026-12-09T02:00:00Z", true)
	instantane("vm/100", "2026-12-10T02:00:00Z", true)
	instantane("vm/100", "2026-12-11T02:00:00Z", false) // en cours
	instantane("ct/105", "2026-12-10T03:00:00Z", true)
	instantane("ns/prod/vm/200", "2026-12-08T01:00:00Z", true)
	instantane("ns/prod/ns/vieux/host/pc", "2026-01-01T00:00:00Z", true)
	fichier(filepath.Join(store, "vm/100/notes"), "\n web\x07 principal \nsuite")
	fichier(filepath.Join(store, "vm/100/owner"), "root@pam")
	if err := os.MkdirAll(filepath.Join(store, ".chunks"), 0o750); err != nil {
		t.Fatal(err)
	}
	// Lien vers un dossier hors du datastore : ignoré.
	ailleurs := filepath.Join(d, "ailleurs", "2026-12-10T02:00:00Z")
	fichier(filepath.Join(ailleurs, "index.json.blob"), "x")
	if err := os.Symlink(filepath.Dir(ailleurs), filepath.Join(store, "vm", "999")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(store, "ct/105/notes")); err != nil {
		t.Fatal(err)
	}
	ancien := configDatastoresPBS
	t.Cleanup(func() { configDatastoresPBS = ancien })
	configDatastoresPBS = filepath.Join(d, "datastore.cfg")
	fichier(configDatastoresPBS, "datastore: store1\n\tcomment principal\n\tpath "+store+"\n\tgc-schedule daily\n\n"+
		"datastore: absent\n\tpath "+filepath.Join(d, "absent")+"\n\ndatastore: relatif\n\tpath pas/absolu\n")
	ds, err := lireDatastoresPBS()
	if err != nil {
		t.Fatal(err)
	}
	if len(ds) != 2 || ds[0].Nom != "store1" || ds[1].Nom != "absent" || len(ds[1].Groupes) != 0 {
		t.Fatalf("datastores : %+v", ds)
	}
	gs := ds[0].Groupes
	if len(gs) != 4 {
		t.Fatalf("groupes : %+v", gs)
	}
	par := map[string]GroupePBS{}
	for _, g := range gs {
		par[g.NS+"|"+g.Type+"/"+g.ID] = g
	}
	vm := par["|vm/100"]
	if !vm.Derniere.Equal(time.Date(2026, 12, 10, 2, 0, 0, 0, time.UTC)) || vm.Nombre != 3 || vm.Notes != "web principal" {
		t.Errorf("vm/100 : %+v", vm)
	}
	if ct := par["|ct/105"]; ct.Nombre != 1 || ct.Notes != "" {
		t.Errorf("ct/105 (notes en lien ignorées) : %+v", ct)
	}
	if g := par["prod|vm/200"]; g.Nombre != 1 {
		t.Errorf("espace de noms : %+v", par)
	}
	if g := par["prod/vieux|host/pc"]; g.Derniere.Year() != 2026 {
		t.Errorf("espace de noms imbriqué : %+v", par)
	}
	if _, ok := par["|vm/999"]; ok {
		t.Error("lien suivi")
	}
	if ds[0].Total == 0 || ds[0].Libre == 0 || ds[0].Libre > ds[0].Total {
		t.Errorf("place : %d / %d", ds[0].Libre, ds[0].Total)
	}
}

// Plafond de groupes, et rien hors d'un PBS.
func TestDatastoresPBSLimites(t *testing.T) {
	d := t.TempDir()
	for i := range MaxGroupesPBS + 3 {
		if err := os.MkdirAll(filepath.Join(d, "s", "vm", string(rune('a'+i%26))+string(rune('a'+i/26%26))+string(rune('a'+i/676))), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	ancien := configDatastoresPBS
	t.Cleanup(func() { configDatastoresPBS = ancien })
	configDatastoresPBS = filepath.Join(d, "absent.cfg")
	if ds, err := lireDatastoresPBS(); ds != nil || err != nil {
		t.Fatalf("hors PBS : %v %v", ds, err)
	}
	configDatastoresPBS = filepath.Join(d, "datastore.cfg")
	if err := os.WriteFile(configDatastoresPBS, []byte("datastore: s\n\tpath "+filepath.Join(d, "s")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ds, err := lireDatastoresPBS()
	if err != nil || len(ds) != 1 || len(ds[0].Groupes) != MaxGroupesPBS || !ds[0].Tronque {
		t.Fatalf("plafond : %d groupes, tronqué %v, %v", len(ds[0].Groupes), ds[0].Tronque, err)
	}
}

// Datastore sur S3 (PBS 4, retour du 17/12) : ligne « backend … type=s3 »,
// avant ou après « path » ; les autres sortes de section sont ignorées.
func TestDatastoresS3(t *testing.T) {
	cfg := []byte(`datastore: local
	path /mnt/datastore/local
	gc-schedule daily

datastore: s3-offsite
	backend bucket=sauvegardes,client=ovh,type=s3
	path /mnt/datastore/s3-cache

datastore: next-offsite
	path /mnt/datastore/next-cache
	backend type=s3,client=next,bucket=pbs

s3-endpoint: ovh
	backend type=s3
`)
	s3 := datastoresS3(cfg)
	if !s3["s3-offsite"] || !s3["next-offsite"] || s3["local"] || s3["ovh"] || len(s3) != 2 {
		t.Fatalf("datastores S3 : %v", s3)
	}
	if l := lireConfigDatastores(cfg); len(l) != 3 || l[1][1] != "/mnt/datastore/s3-cache" || l[2][1] != "/mnt/datastore/next-cache" {
		t.Fatalf("chemins : %v", l)
	}
}

// SPEC § 274 : « vm », « ns » ou un groupe changés en lien vers un autre
// dossier : root ne lit pas hors du datastore.
func TestDatastoresPBSLiensHorsDatastore(t *testing.T) {
	d := t.TempDir()
	store, ailleurs := filepath.Join(d, "store"), filepath.Join(d, "ailleurs")
	for _, x := range []string{store, filepath.Join(ailleurs, "secret", "2026-12-10T02:00:00Z"), filepath.Join(ailleurs, "client", "vm", "100")} {
		if err := os.MkdirAll(x, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []string{"vm", "ns"} {
		if err := os.Symlink(ailleurs, filepath.Join(store, n)); err != nil {
			t.Fatal(err)
		}
	}
	ancien := configDatastoresPBS
	t.Cleanup(func() { configDatastoresPBS = ancien })
	configDatastoresPBS = filepath.Join(d, "datastore.cfg")
	if err := os.WriteFile(configDatastoresPBS, []byte("datastore: s\n\tpath "+store+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ds, err := lireDatastoresPBS()
	if err != nil || len(ds) != 1 || len(ds[0].Groupes) != 0 {
		t.Fatalf("lu hors du datastore : %+v %v", ds, err)
	}
}
