// SPDX-License-Identifier: GPL-3.0-or-later

package journal

import (
	"errors"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// erreurCanalAbsent : ERROR_EVT_CHANNEL_NOT_FOUND (outil pas installé).
const erreurCanalAbsent = windows.Errno(15007)

// ErrCanalAbsent : le journal n'existe pas sur cette machine.
var ErrCanalAbsent = errors.New("journal absent")

// DerniersEvenements : les n derniers événements du journal canal qui
// répondent à la requête XPath (du plus récent au plus ancien). Lecture
// seule, sans curseur ni fichier : à appeler toutes les quelques minutes.
func DerniersEvenements(canal, requete string, n int) ([]EvenementCourt, error) {
	return derniers(canal, requete, n, false)
}

// DerniersEvenementsXML : pareil, avec le contenu de chaque événement.
func DerniersEvenementsXML(canal, requete string, n int) ([]EvenementCourt, error) {
	return derniers(canal, requete, n, true)
}

func derniers(canal, requete string, n int, contenu bool) ([]EvenementCourt, error) {
	if err := procEvtQuery.Find(); err != nil {
		return nil, err
	}
	ctx, _, err := procEvtCreateRenderContext.Call(0, 0, evtRenderContextSystem)
	if ctx == 0 {
		return nil, err
	}
	defer fermer(ctx)
	q, err := requeter(canal, requete, evtQueryReverseDirection)
	if err != nil {
		if errors.Is(err, erreurCanalAbsent) {
			return nil, ErrCanalAbsent
		}
		return nil, err
	}
	defer fermer(q)
	l := &Lecteur{contexte: ctx, tampon: make([]byte, 4096), texte: make([]uint16, texteGarde)}
	var out []EvenementCourt
	var poignees [evenementsParAppel]uintptr
	for len(out) < n {
		var rendus uint32
		r, _, err := procEvtNext.Call(q, uintptr(min(n-len(out), evenementsParAppel)), uintptr(unsafe.Pointer(&poignees[0])), 0, 0, uintptr(unsafe.Pointer(&rendus)))
		if r == 0 {
			if errors.Is(err, erreurPlusDElements) {
				break
			}
			return out, err
		}
		if rendus == 0 {
			break
		}
		for _, h := range poignees[:rendus] {
			if v, err := l.proprietes(h); err == nil {
				e := EvenementCourt{}
				if v[proprieteIDEvenement].genre == typeUint16 {
					e.ID = uint16(v[proprieteIDEvenement].valeur)
				}
				if v[proprieteNiveau].genre == typeOctet {
					e.Niveau = uint8(v[proprieteNiveau].valeur)
				}
				if v[proprieteDate].genre == typeFiletime {
					ft := windows.Filetime{LowDateTime: uint32(v[proprieteDate].valeur), HighDateTime: uint32(v[proprieteDate].valeur >> 32)}
					e.Temps = time.Unix(0, ft.Nanoseconds())
				}
				if contenu {
					e.XML = l.enXML(h)
				}
				out = append(out, e)
			}
			fermer(h)
		}
	}
	return out, nil
}
