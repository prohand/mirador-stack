// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"strconv"
	"sync"

	"mirador-stack/internal/server/annonces"
)

// Alertes réévaluées dès qu'une sonde tombe ou revient (SPEC § 523), sans
// attendre le rythme de la règle (30 s). Vaut pour les sondes du serveur et
// pour celles des collecteurs, à l'arrivée de leur essai.

// echecsPourAlerte : deux essais ratés de suite, comme la règle SondeEnEchec.
const echecsPourAlerte = 2

// maxSondesBasses : borne de la mémoire (1 000 sondes au plus dans un parc).
const maxSondesBasses = 10_000

type sondesBasses struct {
	mu sync.Mutex
	m  map[string]bool // machine et nom des sondes en échec
}

// noter : vrai si l'essai change l'état de la sonde (tombée, ou revenue). Une
// sonde jamais vue et qui marche ne change rien. Un premier échec non plus :
// il attend sa confirmation.
func (b *sondesBasses) noter(machine int64, sonde string, echecs int) bool {
	cle := strconv.FormatInt(machine, 10) + "|" + sonde
	b.mu.Lock()
	defer b.mu.Unlock()
	switch basse := b.m[cle]; {
	case echecs >= echecsPourAlerte && !basse:
		if b.m == nil || len(b.m) >= maxSondesBasses {
			b.m = map[string]bool{}
		}
		b.m[cle] = true
		return true
	case echecs == 0 && basse:
		delete(b.m, cle)
		return true
	}
	return false
}

// sondeEssayee : après chaque essai rangé dans la base.
func (s *Serveur) sondeEssayee(machine int64, sonde string, echecs int) {
	if !s.sondesBasses.noter(machine, sonde, echecs) {
		return
	}
	if s.alertes != nil {
		s.alertes.Reveiller()
	}
	s.annonces.Dire(annonces.Sondes, "")
}
