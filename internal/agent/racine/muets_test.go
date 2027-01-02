// SPDX-License-Identifier: GPL-3.0-or-later

//go:build unix

package racine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
)

// progMuet : les disques dont le nom est dans muets ne répondent jamais.
type progMuet struct {
	*progFactices
	muets string
	fin   chan struct{}
}

func (p progMuet) smartDisque(d, typ string) ([]byte, error) {
	if strings.Contains(p.muets, d) {
		<-p.fin
		return nil, errors.New("arrêté")
	}
	return []byte(smartATA), nil
}

func delaisCourts(t *testing.T) {
	a, b, c, d := delaiDisque, delaiSmart, delaiPlacePBS, delaiGroupesPBS
	t.Cleanup(func() { delaiDisque, delaiSmart, delaiPlacePBS, delaiGroupesPBS = a, b, c, d })
	delaiDisque, delaiSmart, delaiPlacePBS, delaiGroupesPBS = 100*time.Millisecond, 250*time.Millisecond, 100*time.Millisecond, 2*time.Second
}

func scanDe(n int) []byte {
	var l []string
	for i := range n {
		l = append(l, fmt.Sprintf(`{"name":"/dev/sd%c","type":"sat"}`, 'a'+i))
	}
	return []byte(`{"devices":[` + strings.Join(l, ",") + `]}`)
}

// Un disque muet ne prend pas le temps des autres, et huit ne bloquent pas le
// passage (SPEC § 625).
func TestSmartDisquesMuets(t *testing.T) {
	delaisCourts(t)
	fin := make(chan struct{})
	defer close(fin)
	l, err := lireSmart(progMuet{&progFactices{scan: scanDe(4)}, "/dev/sdb", fin})
	if len(l) != 3 || !errors.Is(err, errMuet) || !strings.Contains(err.Error(), "/dev/sdb") {
		t.Errorf("un seul muet : %d disques, %v", len(l), err)
	}
	debut := time.Now()
	l, err = lireSmart(progMuet{&progFactices{scan: scanDe(8)}, "/dev/sda /dev/sdb /dev/sdc /dev/sdd /dev/sde /dev/sdf /dev/sdg /dev/sdh", fin})
	if d := time.Since(debut); len(l) != 0 || err == nil || d > time.Second || !strings.Contains(err.Error(), "5 disque(s) pas interrogé(s)") {
		t.Errorf("tous muets : %d disques en %s, %v", len(l), d, err)
	}
}

// Le reste du relevé n'attend pas SMART : la mesure précédente est servie en attendant.
func TestReleveAvantSmart(t *testing.T) {
	delaisCourts(t)
	fin := make(chan struct{})
	defer close(fin)
	cfg := config.Agent{PareFeu: true, Smart: true}
	prog := progMuet{&progFactices{ipt: []byte(iptablesDrop), scan: scanDe(1)}, "/dev/sda", fin}
	t0 := time.Now()
	avant := &Resultat{Smart: []Disque{{Nom: "sda"}}, SmartLu: t0.Add(-time.Hour), PBS: []DatastorePBS{{Nom: "store"}}}
	r := mesurerVite(cfg, t0, avant, prog)
	if r.PareFeu == nil || len(r.Smart) != 1 || !r.SmartLu.Equal(avant.SmartLu) || len(r.PBS) != 1 || len(r.Erreurs) != 0 {
		t.Errorf("relevé rapide : %+v", r)
	}
	if !mesurerLent(r, cfg, t0, prog) || len(r.Smart) != 0 || !r.SmartLu.Equal(t0.UTC()) || r.PBS != nil || len(r.Erreurs) != 1 {
		t.Errorf("relevé complet : %+v", r)
	}
	// Juste après : SMART n'est pas relu, rien à réécrire.
	if mesurerLent(r, cfg, t0.Add(time.Minute), prog) {
		t.Error("relevé réécrit pour rien")
	}
}

// Un datastore sur un partage mort : les autres sont lus.
func TestPBSPartageMort(t *testing.T) {
	delaisCourts(t)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "bon/vm/100/2026-12-25T01:00:00Z"), 0o755); err != nil {
		t.Fatal(err)
	}
	conf := filepath.Join(dir, "datastore.cfg")
	if err := os.WriteFile(conf, []byte("datastore: mort\n\tpath "+dir+"/mort\n\ndatastore: bon\n\tpath "+dir+"/bon\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, p, fin, fini := configDatastoresPBS, placePBS, make(chan struct{}), make(chan struct{})
	configDatastoresPBS = conf
	placePBS = func(chemin string) (uint64, uint64) {
		if strings.HasSuffix(chemin, "/mort") {
			<-fin
			close(fini)
		}
		return p(chemin)
	}
	t.Cleanup(func() {
		close(fin)
		<-fini
		configDatastoresPBS, placePBS = c, p
	})
	l, err := lireDatastoresPBS()
	if !errors.Is(err, errMuet) || !strings.HasSuffix(err.Error(), ": mort") {
		t.Errorf("erreur : %v", err)
	}
	if len(l) != 2 || l[0].Nom != "mort" || l[0].Total != 0 || l[1].Total == 0 || len(l[1].Groupes) != 1 || l[1].Groupes[0].ID != "100" {
		t.Errorf("%+v", l)
	}
}
