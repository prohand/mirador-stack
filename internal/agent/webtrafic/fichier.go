// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"bytes"
	"errors"
	"io"
	"os"
)

// suiviFichier : un fichier de journal suivi comme « tail -F » :
//   - à la première ouverture, lecture à partir de la fin (pas de relecture
//     du passé, pas de pic de charge au démarrage) ;
//   - rotation (le chemin désigne un autre fichier) : fin de l'ancien
//     fichier lue (en plusieurs passages s'il en reste beaucoup), puis le
//     nouveau depuis le début ;
//   - troncature (taille plus petite que la position) : reprise au début.
//
// Seulement des fichiers ordinaires ; un lien symbolique n'est pas suivi.
type suiviFichier struct {
	chemin string
	src    *source

	f      *os.File
	info   os.FileInfo // du fichier ouvert (rotation : os.SameFile)
	pos    int64
	deja   bool   // déjà ouvert une fois (après une rotation : depuis le début)
	reste  []byte // fin de ligne pas encore complète
	tampon []byte
}

// Bornes de lecture.
const (
	// maxParPassage : octets lus par fichier et par seconde au plus (le
	// reste au passage suivant : un gros retard ne bloque pas les autres).
	maxParPassage = 4 << 20
	tailleBloc    = 64 << 10
)

// errPasFichier : le chemin n'est pas un fichier ordinaire.
var errPasFichier = errors.New("pas un fichier ordinaire")

// lire : nouvelles lignes complètes, passées une à une à ligne.
func (s *suiviFichier) lire(ligne func(string)) error {
	if s.f == nil {
		if err := s.ouvrir(); err != nil {
			return err
		}
	}
	// Rotation : le chemin désigne un autre fichier. On finit l'ancien.
	if st, err := os.Lstat(s.chemin); err == nil && !os.SameFile(st, s.info) && st.Mode().IsRegular() {
		if fini, err := s.lireBloc(ligne); err == nil && !fini {
			return nil // la suite de l'ancien au passage suivant
		}
		s.fermer()
		if err := s.ouvrir(); err != nil {
			return err
		}
	}
	// Troncature (copytruncate) : reprise au début.
	if st, err := s.f.Stat(); err == nil && st.Size() < s.pos {
		s.pos, s.reste = 0, s.reste[:0]
		if _, err := s.f.Seek(0, io.SeekStart); err != nil {
			s.fermer()
			return err
		}
	}
	_, err := s.lireBloc(ligne)
	return err
}

// ouvrir : fichier ordinaire seulement ; à la fin la première fois, au
// début après une rotation.
func (s *suiviFichier) ouvrir() error {
	st, err := os.Lstat(s.chemin)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return errPasFichier
	}
	f, err := os.Open(s.chemin)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil || !os.SameFile(st, info) {
		_ = f.Close()
		if err == nil {
			err = errPasFichier // remplacé entre les deux appels
		}
		return err
	}
	s.f, s.info, s.reste = f, info, s.reste[:0]
	s.pos = 0
	if !s.deja {
		if s.pos, err = f.Seek(0, io.SeekEnd); err != nil {
			s.fermer()
			return err
		}
	}
	s.deja = true
	return nil
}

// lireBloc : lit jusqu'à la fin (au plus maxParPassage) et découpe les
// lignes. Vrai : plus rien à lire pour l'instant.
func (s *suiviFichier) lireBloc(ligne func(string)) (bool, error) {
	if s.tampon == nil {
		s.tampon = make([]byte, tailleBloc)
	}
	lus := 0
	for lus < maxParPassage {
		n, err := s.f.Read(s.tampon)
		if n > 0 {
			lus += n
			s.pos += int64(n)
			s.decouper(s.tampon[:n], ligne)
		}
		if err == io.EOF || n == 0 {
			return true, nil
		}
		if err != nil {
			s.fermer()
			return false, err
		}
	}
	return false, nil
}

// decouper : lignes complètes ; une ligne plus longue que LongueurMax est
// jetée (comptée illisible : passée vide de sens, elle échouera).
func (s *suiviFichier) decouper(b []byte, ligne func(string)) {
	for len(b) > 0 {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			if len(s.reste)+len(b) > LongueurMax {
				s.reste = append(s.reste[:0], '!') // ligne trop longue : marquée
				return
			}
			s.reste = append(s.reste, b...)
			return
		}
		morceau := b[:i]
		b = b[i+1:]
		if len(s.reste) > 0 {
			if s.reste[0] == '!' && len(s.reste) == 1 {
				ligne("!") // fin d'une ligne trop longue : illisible
				s.reste = s.reste[:0]
				continue
			}
			morceau = append(s.reste, morceau...)
			s.reste = s.reste[:0]
		}
		ligne(string(morceau))
	}
}

func (s *suiviFichier) fermer() {
	if s.f != nil {
		_ = s.f.Close()
		s.f = nil
	}
}
