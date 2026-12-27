// SPDX-License-Identifier: GPL-3.0-or-later

//go:build unix

package collect

import (
	"io"
	"io/fs"
	"syscall"
)

// fichierLu : lecture par appels système directs (SPEC § 451). os.Open
// réserve un objet et inscrit chaque fichier auprès du noyau pour l'attente
// (epoll), inutile pour /proc et /sys : c'était plus d'un dixième du cycle.
type fichierLu int

func ouvrir(chemin string) (fichierLu, error) {
	for {
		fd, err := syscall.Open(chemin, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			// Même erreur qu'os.Open : le chemin reste dans le journal.
			return -1, &fs.PathError{Op: "open", Path: chemin, Err: err}
		}
		return fichierLu(fd), nil
	}
}

// lire : comme os.File.Read (io.EOF à la fin du fichier).
func (f fichierLu) lire(b []byte) (int, error) {
	for {
		n, err := syscall.Read(int(f), b)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return 0, &fs.PathError{Op: "read", Path: "/proc ou /sys", Err: err}
		}
		if n <= 0 {
			return 0, io.EOF
		}
		return n, nil
	}
}

func (f fichierLu) fermer() { _ = syscall.Close(int(f)) }
