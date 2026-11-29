// SPDX-License-Identifier: GPL-3.0-or-later

package agent

import "time"

// Saut d'horloge (revue du 29/11, A4) : l'heure du système change d'un coup
// (réglage à la main, NTP qui corrige un gros écart, retour de veille,
// pile de l'horloge vide au démarrage). Les points partent alors avec une
// heure fausse ou décalée, et le serveur peut les écarter. On le repère en
// comparant, entre deux relevés, l'écart de l'heure murale et celui de
// l'horloge monotone (qui ne saute jamais) ; on l'écrit au journal.
//
// Coût : deux lectures d'horloge et une soustraction par cycle.
type sautHorloge struct {
	vu       bool
	murPrec  time.Time     // heure murale du relevé précédent
	monoPrec time.Duration // horloge monotone du relevé précédent
	// Dernier message (horloge monotone) : une ligne par 10 min au plus.
	signale    bool
	monoSignal time.Duration
}

const (
	// seuilSautHorloge : écart au-delà duquel on parle de saut.
	seuilSautHorloge = 2 * time.Minute
	// rythmeMessageSaut : au plus une ligne au journal par 10 min.
	rythmeMessageSaut = 10 * time.Minute
)

// noter : à appeler à chaque relevé, avec l'heure murale (sans lecture
// monotone) et le temps écoulé sur l'horloge monotone depuis un point fixe.
// Renvoie l'écart (mur − monotone) depuis le relevé précédent, et vrai s'il
// faut l'écrire au journal.
func (s *sautHorloge) noter(mur time.Time, mono time.Duration) (ecart time.Duration, signaler bool) {
	if s.vu {
		ecart = mur.Sub(s.murPrec) - (mono - s.monoPrec)
	}
	s.vu, s.murPrec, s.monoPrec = true, mur, mono
	if ecart.Abs() <= seuilSautHorloge {
		return ecart, false
	}
	if s.signale && mono-s.monoSignal < rythmeMessageSaut {
		return ecart, false
	}
	s.signale, s.monoSignal = true, mono
	return ecart, true
}
