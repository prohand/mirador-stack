// SPDX-License-Identifier: GPL-3.0-or-later

package journal

// Lecture d'un fichier de syslog (FreeBSD : /var/log/messages, SPEC § 175).
// Sans étiquette de compilation : testé sous Linux ; lecteur_freebsd.go
// l'utilise.
//
// Principe : toutes les 2 s, lecture de ce qui a été ajouté depuis la
// dernière position (1 Mio au plus par passage). Position = numéro d'inode
// et décalage : un fichier remplacé (rotation par newsyslog) est relu depuis
// le début ; un fichier raccourci aussi. Une ligne pas encore terminée
// attend le passage suivant.

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// suiviFichier : position de lecture dans un fichier de syslog.
type suiviFichier struct {
	chemin string
	inode  uint64
	pos    int64
	tampon []byte
}

// tailleMaxPassage : octets lus au plus par passage (protection mémoire).
const tailleMaxPassage = 1 << 20

var reCurseurFichier = regexp.MustCompile(`^ino=([0-9]{1,20});pos=([0-9]{1,20})$`)

// curseur : position sous forme de texte (gardée sur disque).
func (s *suiviFichier) curseur() string { return fmt.Sprintf("ino=%d;pos=%d", s.inode, s.pos) }

// reprendre relit une position enregistrée (faux si illisible).
func (s *suiviFichier) reprendre(c string) bool {
	m := reCurseurFichier.FindStringSubmatch(c)
	if m == nil {
		return false
	}
	ino, e1 := strconv.ParseUint(m[1], 10, 64)
	pos, e2 := strconv.ParseInt(m[2], 10, 64)
	if e1 != nil || e2 != nil || pos < 0 {
		return false
	}
	s.inode, s.pos = ino, pos
	return true
}

// lire renvoie les lignes complètes ajoutées depuis la dernière position.
// inode : celui du fichier ouvert (donné par l'appelant, propre au système).
// depuisFin : premier passage sans position, on part de la fin.
func (s *suiviFichier) lire(f *os.File, inode uint64, taille int64, depuisFin bool) ([][]byte, error) {
	switch {
	case depuisFin:
		s.inode, s.pos = inode, taille
		return nil, nil
	case inode != s.inode || taille < s.pos:
		s.inode, s.pos = inode, 0 // fichier remplacé ou vidé
	}
	if taille == s.pos {
		return nil, nil
	}
	n := min(taille-s.pos, tailleMaxPassage)
	if int64(cap(s.tampon)) < n {
		s.tampon = make([]byte, n)
	}
	b := s.tampon[:n]
	lu, err := f.ReadAt(b, s.pos)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	b = b[:lu]
	fin := bytes.LastIndexByte(b, '\n')
	if fin < 0 {
		if int64(lu) == tailleMaxPassage {
			s.pos += int64(lu) // ligne démesurée : sautée
		}
		return nil, nil
	}
	s.pos += int64(fin + 1)
	return bytes.Split(b[:fin], []byte{'\n'}), nil
}

// analyserSyslog lit une ligne au format BSD (« Dec  9 17:21:40 hôte
// programme[pid]: message ») ; année : celle de maintenant (l'année
// précédente si la date tomberait dans le futur, au passage de l'an).
func analyserSyslog(ligne []byte, maintenant time.Time, e *Entree) bool {
	if len(ligne) < 16 || ligne[3] != ' ' || ligne[6] != ' ' {
		return false
	}
	t, err := time.ParseInLocation("Jan _2 15:04:05", string(ligne[:15]), maintenant.Location())
	if err != nil {
		return false
	}
	t = t.AddDate(maintenant.Year(), 0, 0)
	if t.After(maintenant.Add(24 * time.Hour)) {
		t = t.AddDate(-1, 0, 0)
	}
	reste := strings.TrimLeft(string(ligne[15:]), " ")
	// Hôte, puis « programme[pid]: » (absent pour « last message repeated »).
	if i := strings.IndexByte(reste, ' '); i > 0 {
		reste = reste[i+1:]
	} else {
		return false
	}
	*e = Entree{Temps: t, Priorite: 6, Transport: "syslog", Message: reste}
	if i := strings.Index(reste, ": "); i > 0 && i <= 64 && !strings.ContainsAny(reste[:i], " \t") {
		ident := reste[:i]
		if j := strings.IndexByte(ident, '['); j > 0 {
			ident = ident[:j]
		}
		e.Ident, e.Message = ident, reste[i+2:]
		if ident == "kernel" {
			e.Transport = "kernel"
		}
	}
	e.Priorite = prioriteDevinee(e.Message)
	return e.Message != ""
}

// prioriteDevinee : le fichier ne garde pas la priorité syslog ; quelques
// mots courants la donnent à peu près (pour les filtres « erreurs »).
func prioriteDevinee(m string) int {
	b := strings.ToLower(m)
	switch {
	case strings.Contains(b, "panic") || strings.Contains(b, "fatal"):
		return 2
	case strings.Contains(b, "error") || strings.Contains(b, "fail"):
		return 3
	case strings.Contains(b, "warn"):
		return 4
	}
	return 6
}
