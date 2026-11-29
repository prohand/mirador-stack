// SPDX-License-Identifier: GPL-3.0-or-later

package stockage

import (
	"sync/atomic"
	"time"
)

// Sante : le moteur arrive-t-il encore à écrire sur disque ? (revue du
// 29/11, S3). Sans cela, le serveur pouvait ne plus rien écrire (disque
// plein) sans que personne ne le voie : le heartbeat et /sante restaient
// « ok ».
//
// Deux heures sont gardées (atomiques, sans verrou : coût négligeable sur
// le chemin d'écriture) :
//   - la dernière écriture réussie ;
//   - le premier échec depuis cette réussite (0 = pas d'échec en cours).
//
// Un moteur qui n'a jamais rien tenté d'écrire n'est pas en panne (serveur
// sans aucune réception) : la panne n'existe que s'il y a eu un échec.
type Sante struct {
	reussie     atomic.Int64 // ns Unix de la dernière écriture réussie
	echecDepuis atomic.Int64 // ns Unix du premier échec depuis la dernière réussite
	// Echecs : écritures en échec depuis le démarrage (métrique
	// mirador_ecritures_echec_total).
	Echecs atomic.Uint64
}

// Reussite note une écriture réussie à l'instant t.
func (s *Sante) Reussite(t time.Time) {
	s.reussie.Store(t.UnixNano())
	s.echecDepuis.Store(0)
}

// Echec note une écriture en échec à l'instant t.
func (s *Sante) Echec(t time.Time) {
	s.Echecs.Add(1)
	s.echecDepuis.CompareAndSwap(0, t.UnixNano())
}

// DerniereReussite : heure de la dernière écriture réussie (zéro si aucune).
func (s *Sante) DerniereReussite() time.Time {
	if n := s.reussie.Load(); n != 0 {
		return time.Unix(0, n)
	}
	return time.Time{}
}

// EnPanne : vrai si les écritures échouent sans interruption depuis plus de
// delai à l'instant t. Renvoie aussi le début de la panne.
func (s *Sante) EnPanne(t time.Time, delai time.Duration) (bool, time.Time) {
	n := s.echecDepuis.Load()
	if n == 0 {
		return false, time.Time{}
	}
	depuis := time.Unix(0, n)
	return t.Sub(depuis) > delai, depuis
}
