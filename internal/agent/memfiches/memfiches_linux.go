// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

// Package memfiches évite que l'agent soit arrêté par sa propre limite de
// mémoire quand il regarde beaucoup de fichiers (SPEC § 541).
//
// Lire la taille d'un fichier fait garder sa fiche en mémoire par le noyau, et
// systemd compte ces fiches dans la limite du service. Au milieu d'une lecture
// sur ext4, le noyau n'a pas le droit d'en jeter : à la limite, il tue le
// programme. Celui-ci fait donc de la place avant, en demandant de la mémoire
// qu'il rend aussitôt : à ce moment-là, le noyau peut jeter les fiches.
package memfiches

import (
	"os"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

const (
	pas   = 2048    // fichiers entre deux contrôles, 3 à 4 Mo de fiches
	page  = 4096    // une écriture par page suffit
	marge = 8 << 20 // dépassement demandé, ce que le noyau jette au moins
)

// Suivi : un par lecture de dossiers. nil : rien à faire.
type Suivi struct {
	fichier string
	limite  int64 // 0 : pas de limite, rien à faire
	vus     int
}

// Ouvrir trouve la limite du service.
func Ouvrir() *Suivi { return ouvrir("") }

// ouvrir : base est vide, sauf dans les tests.
func ouvrir(base string) *Suivi {
	// Premier contrôle dès le premier fichier : sinon, beaucoup de petites
	// lectures rempliraient la mémoire sans jamais être vues.
	s := &Suivi{vus: pas - 1}
	brut, err := os.ReadFile(base + "/proc/self/cgroup") // #nosec G304 -- chemin fixe
	if err != nil {
		return s
	}
	for _, l := range strings.Split(string(brut), "\n") {
		if c, ok := strings.CutPrefix(l, "0::/"); ok {
			d := base + "/sys/fs/cgroup/" + c
			s.fichier, s.limite = d+"/memory.current", nombre(d+"/memory.max") // « max » : 0
		}
	}
	return s
}

// nombre : 0 si le fichier manque ou n'est pas un nombre.
func nombre(chemin string) int64 {
	brut, err := os.ReadFile(chemin) // #nosec G304 G703 -- fichier du noyau, chemin lu dans /proc
	if err != nil {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(brut)), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// Fichier : à appeler pour chaque fichier ou dossier regardé.
func (s *Suivi) Fichier() {
	if s == nil || s.limite == 0 {
		return
	}
	if s.vus++; s.vus < pas {
		return
	}
	s.vus = 0
	faireDeLaPlace(s.fichier, s.limite)
}

// Une demande à la fois : deux lectures en même temps dépasseraient la limite
// pour de bon.
var une sync.Mutex

func faireDeLaPlace(fichier string, limite int64) {
	une.Lock()
	defer une.Unlock()
	n := aDemander(nombre(fichier), limite)
	if n == 0 {
		return
	}
	b, err := unix.Mmap(-1, 0, int(n), unix.PROT_READ|unix.PROT_WRITE, unix.MAP_PRIVATE|unix.MAP_ANON)
	if err != nil {
		return
	}
	for i := 0; i < len(b); i += page {
		b[i] = 1
	}
	_ = unix.Munmap(b)
}

// aDemander : rien sous les trois quarts de la limite ; au-delà, de quoi la
// dépasser un peu.
func aDemander(utilise, limite int64) int64 {
	if utilise < limite/4*3 {
		return 0
	}
	return max(limite-utilise, 0) + marge
}
