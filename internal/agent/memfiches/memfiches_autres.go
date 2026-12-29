// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux

// Package memfiches : utile sous Linux seulement (voir memfiches_linux.go).
package memfiches

// Suivi : rien à suivre ici.
type Suivi struct{}

// Ouvrir ne fait rien ici.
func Ouvrir() *Suivi { return nil }

// Fichier ne fait rien ici.
func (*Suivi) Fichier() {}
