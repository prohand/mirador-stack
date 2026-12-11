// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package racine

import "golang.org/x/sys/unix"

// placeDossier : taille et place disponible du système de fichiers d'un
// dossier (0, 0 si illisible).
func placeDossier(chemin string) (total, libre uint64) {
	var st unix.Statfs_t
	if unix.Statfs(chemin, &st) != nil || st.Bsize <= 0 {
		return 0, 0
	}
	return st.Blocks * uint64(st.Bsize), st.Bavail * uint64(st.Bsize) // #nosec G115 -- Bsize > 0
}
