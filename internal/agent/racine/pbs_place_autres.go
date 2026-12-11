// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux

package racine

// placeDossier : PBS n'existe que sous Linux.
func placeDossier(string) (total, libre uint64) { return 0, 0 }
