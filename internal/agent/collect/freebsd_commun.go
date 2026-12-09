// SPDX-License-Identifier: GPL-3.0-or-later

package collect

// Lecture des structures renvoyées par sysctl sous FreeBSD (SPEC § 175).
// Sans étiquette de compilation : ces calculs sont testés sous Linux avec
// des octets d'exemple ; freebsd.go fait les appels système.
//
// Les structures C lues ici (FreeBSD 13 et plus, 64 et 32 bits) :
//   - kern.cp_times : long[CPUSTATES] par processeur (tics) ;
//   - kern.clockrate : struct clockinfo { int hz, tick, spare, stathz, profhz } ;
//   - vm.loadavg : struct loadavg { uint32 ldavg[3]; long fscale } ;
//   - vm.swap_info.N : struct xswdev { u_int version; dev_t dev; int flags,
//     nblks, used } (version 2 : dev_t sur 64 bits) ;
//   - net.link.generic.ifdata.N.general : struct ifmibdata (nom, 9 int, puis
//     struct if_data alignée sur 8 octets).

import (
	"bytes"
	"encoding/binary"
)

// modesCPUFreeBSD : ordre des compteurs de kern.cp_times (CP_USER, CP_NICE,
// CP_SYS, CP_INTR, CP_IDLE), nommés comme node_exporter sous Linux.
var modesCPUFreeBSD = [5]string{"user", "nice", "system", "irq", "idle"}

// lireLong lit un « long » C (8 octets en 64 bits, 4 en 32 bits).
func lireLong(b []byte, taille int) uint64 {
	if taille == 8 {
		return binary.LittleEndian.Uint64(b)
	}
	return uint64(binary.LittleEndian.Uint32(b))
}

// tempsProcesseurs : tics par processeur et par mode (kern.cp_times).
func tempsProcesseurs(brut []byte, tailleLong int) [][5]uint64 {
	pas := 5 * tailleLong
	var out [][5]uint64
	for i := 0; i+pas <= len(brut); i += pas {
		var t [5]uint64
		for j := range t {
			t[j] = lireLong(brut[i+j*tailleLong:], tailleLong)
		}
		out = append(out, t)
	}
	return out
}

// frequenceStat : stathz de struct clockinfo (tics par seconde des
// compteurs de kern.cp_times) ; 0 si illisible.
func frequenceStat(brut []byte) uint32 {
	if len(brut) < 16 {
		return 0
	}
	return binary.LittleEndian.Uint32(brut[12:16])
}

// chargeMoyenne : charge sur 1, 5 et 15 min (vm.loadavg).
func chargeMoyenne(brut []byte, tailleLong int) ([3]float64, bool) {
	var c [3]float64
	debut := 12 // fscale suit les trois uint32, aligné sur la taille d'un long
	if tailleLong == 8 {
		debut = 16
	}
	if len(brut) < debut+tailleLong {
		return c, false
	}
	echelle := float64(lireLong(brut[debut:], tailleLong))
	if echelle == 0 {
		return c, false
	}
	for i := range c {
		c[i] = float64(binary.LittleEndian.Uint32(brut[4*i:])) / echelle
	}
	return c, true
}

// echangeFreeBSD : blocs (pages) d'une zone d'échange et blocs utilisés
// (struct xswdev, version 2).
func echangeFreeBSD(brut []byte) (blocs, utilises uint64, ok bool) {
	if len(brut) < 28 || binary.LittleEndian.Uint32(brut[0:4]) != 2 {
		return 0, 0, false
	}
	nb := int32(binary.LittleEndian.Uint32(brut[20:24])) // #nosec G115 -- int C relu tel quel
	u := int32(binary.LittleEndian.Uint32(brut[24:28]))  // #nosec G115 -- int C relu tel quel
	if nb < 0 || u < 0 || u > nb {
		return 0, 0, false
	}
	return uint64(nb), uint64(u), true
}

// statsInterface : compteurs d'une interface (struct if_data).
type statsInterface struct {
	Nom                          string
	Lien                         uint8 // LINK_STATE_UP = 2
	Debit                        uint64
	PaquetsRecus, ErreursRecues  uint64
	PaquetsEnvoyes, ErreursEnvoi uint64
	OctetsRecus, OctetsEnvoyes   uint64
	PertesRecues, PertesEnvoi    uint64
}

// Positions dans struct ifmibdata puis struct if_data (FreeBSD 11 et plus).
const (
	debutIfData   = 56 // 16 (nom) + 9 int (36) = 52, aligné sur 8
	tailleIfDataM = 128
	lienActif     = 2 // LINK_STATE_UP
)

// statsIfmib lit net.link.generic.ifdata.N.general. ok faux si la structure
// ne ressemble pas à celle attendue (ifi_datalen trop petit) : rien n'est
// envoyé plutôt que des valeurs fausses.
func statsIfmib(brut []byte) (statsInterface, bool) {
	var s statsInterface
	if len(brut) < debutIfData+tailleIfDataM {
		return s, false
	}
	nom := brut[:16]
	if i := bytes.IndexByte(nom, 0); i >= 0 {
		nom = nom[:i]
	}
	d := brut[debutIfData:]
	if lg := binary.LittleEndian.Uint16(d[6:8]); lg < tailleIfDataM || len(nom) == 0 {
		return s, false
	}
	u := func(pos int) uint64 { return binary.LittleEndian.Uint64(d[pos:]) }
	s.Nom = string(nom)
	s.Lien = d[4]
	s.Debit = u(16)
	s.PaquetsRecus, s.ErreursRecues = u(24), u(32)
	s.PaquetsEnvoyes, s.ErreursEnvoi = u(40), u(48)
	s.OctetsRecus, s.OctetsEnvoyes = u(64), u(72)
	s.PertesRecues, s.PertesEnvoi = u(96), u(104)
	return s, true
}

// chaineC : texte terminé par un octet nul (champs de struct statfs).
func chaineC(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return string(b)
}
