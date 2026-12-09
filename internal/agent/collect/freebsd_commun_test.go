// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"encoding/binary"
	"testing"
)

// Octets construits comme le noyau FreeBSD les rend (petit-boutiste).
func TestStructuresFreeBSD(t *testing.T) {
	// kern.cp_times : 2 processeurs, 64 bits puis 32 bits.
	for _, taille := range []int{8, 4} {
		var brut []byte
		for i := uint64(0); i < 10; i++ {
			v := make([]byte, taille)
			if taille == 8 {
				binary.LittleEndian.PutUint64(v, 100+i)
			} else {
				binary.LittleEndian.PutUint32(v, uint32(100+i))
			}
			brut = append(brut, v...)
		}
		p := tempsProcesseurs(brut, taille)
		if len(p) != 2 || p[0][0] != 100 || p[0][4] != 104 || p[1][0] != 105 || p[1][4] != 109 {
			t.Fatalf("cp_times (%d) : %v", taille, p)
		}
	}
	// kern.clockrate : stathz en 4e position.
	cl := make([]byte, 20)
	binary.LittleEndian.PutUint32(cl[12:], 127)
	if frequenceStat(cl) != 127 || frequenceStat(cl[:8]) != 0 {
		t.Fatal("stathz")
	}
	// vm.loadavg : 0,5 / 1 / 2 avec fscale 2048.
	for _, taille := range []int{8, 4} {
		la := make([]byte, 24)
		binary.LittleEndian.PutUint32(la[0:], 1024)
		binary.LittleEndian.PutUint32(la[4:], 2048)
		binary.LittleEndian.PutUint32(la[8:], 4096)
		pos := 12
		if taille == 8 {
			pos = 16
		}
		binary.LittleEndian.PutUint32(la[pos:], 2048)
		if c, ok := chargeMoyenne(la, taille); !ok || c != [3]float64{0.5, 1, 2} {
			t.Fatalf("loadavg (%d) : %v %v", taille, c, ok)
		}
	}
	// xswdev version 2 : 1000 blocs dont 250 utilisés.
	sw := make([]byte, 28)
	binary.LittleEndian.PutUint32(sw[0:], 2)
	binary.LittleEndian.PutUint32(sw[20:], 1000)
	binary.LittleEndian.PutUint32(sw[24:], 250)
	if nb, u, ok := echangeFreeBSD(sw); !ok || nb != 1000 || u != 250 {
		t.Fatalf("xswdev : %d %d %v", nb, u, ok)
	}
	binary.LittleEndian.PutUint32(sw[0:], 1) // ancienne version : refusée
	if _, _, ok := echangeFreeBSD(sw); ok {
		t.Fatal("xswdev version 1 acceptée")
	}
	// ifmibdata : « vtnet0 », lien actif, 1 Gbit/s, compteurs.
	im := make([]byte, debutIfData+152)
	copy(im, "vtnet0")
	d := im[debutIfData:]
	d[4] = lienActif
	binary.LittleEndian.PutUint16(d[6:], 152)
	for pos, v := range map[int]uint64{16: 1e9, 24: 11, 32: 12, 40: 13, 48: 14, 64: 15, 72: 16, 96: 17, 104: 18} {
		binary.LittleEndian.PutUint64(d[pos:], v)
	}
	s, ok := statsIfmib(im)
	if !ok || s.Nom != "vtnet0" || s.Lien != lienActif || s.Debit != 1e9 || s.PaquetsRecus != 11 || s.ErreursRecues != 12 ||
		s.PaquetsEnvoyes != 13 || s.ErreursEnvoi != 14 || s.OctetsRecus != 15 || s.OctetsEnvoyes != 16 || s.PertesRecues != 17 || s.PertesEnvoi != 18 {
		t.Fatalf("ifmib : %+v %v", s, ok)
	}
	binary.LittleEndian.PutUint16(d[6:], 64) // ifi_datalen inattendu : rien plutôt que faux
	if _, ok := statsIfmib(im); ok {
		t.Fatal("if_data trop court accepté")
	}
	if _, ok := statsIfmib(im[:40]); ok {
		t.Fatal("tampon trop court accepté")
	}
	if chaineC([]byte("ufs\x00\x00x")) != "ufs" {
		t.Fatal("chaineC")
	}
}
