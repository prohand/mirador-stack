// SPDX-License-Identifier: GPL-3.0-or-later

//go:build unix

package racine

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Disques derrière une carte RAID : un nom par disque, disques SATA compris
// (revue du 22/12, SPEC § 285).
func TestSmartMegaraid(t *testing.T) {
	prog := &progFactices{scan: []byte(`{"devices":[{"name":"/dev/sda","type":"sat"},{"name":"/dev/bus/0","type":"megaraid,0"},
		{"name":"/dev/bus/0","type":"sat+megaraid,2"},{"name":"/dev/bus/0","type":"sat+megaraid,2;id"}]}`),
		disques: map[string][]byte{"/dev/sda": []byte(smartATA), "/dev/bus/0": []byte(smartATA)}}
	disques, err := lireSmart(prog)
	if err != nil || len(disques) != 3 {
		t.Fatalf("%+v, %v", disques, err)
	}
	for i, nom := range []string{"sda", "0_megaraid_0", "0_sat_megaraid_2"} {
		if disques[i].Nom != nom {
			t.Errorf("disque %d : %q, %q attendu", i, disques[i].Nom, nom)
		}
	}
}

// Deux certificats de même inode sur deux systèmes de fichiers : tous les
// deux surveillés.
func TestIdentiteFichier(t *testing.T) {
	a := filepath.Join(t.TempDir(), "a.crt")
	ecrireCertificat(t, a, "a", time.Now().Add(time.Hour))
	i1, err := os.Stat(a)
	if err != nil {
		t.Fatal(err)
	}
	i2, err := os.Stat("/dev")
	if err != nil {
		t.Skip(err)
	}
	x, y := identite(i1), identite(i2)
	if x == (idFichier{}) || x.fs == y.fs {
		t.Skipf("un seul système de fichiers ici : %v %v", x, y)
	}
	if y.inode = x.inode; x == y {
		t.Error("même inode sur deux disques : confondus")
	}
}
