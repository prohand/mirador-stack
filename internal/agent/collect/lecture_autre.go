// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !unix

package collect

import "os"

// fichierLu : hors Unix, la lecture ordinaire de Go.
type fichierLu struct{ f *os.File }

func ouvrir(chemin string) (fichierLu, error) {
	f, err := os.Open(chemin) // #nosec G304 -- chemins construits par l'agent
	return fichierLu{f}, err
}

func (f fichierLu) lire(b []byte) (int, error) { return f.f.Read(b) }
func (f fichierLu) fermer()                    { _ = f.f.Close() }
