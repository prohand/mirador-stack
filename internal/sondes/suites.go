// SPDX-License-Identifier: GPL-3.0-or-later

package sondes

import (
	"encoding/json"
	"os"
	"sync"
	"time"

	"mirador-stack/internal/atomique"
)

// Suites : essais ratés de suite de chaque sonde, gardés quand la sonde est
// relancée (réglage reçu) ou quand le programme redémarre (SPEC § 274).
//
// Avant : le compteur repartait de zéro. Une sonde en panne envoyait
// « 1 échec » au lieu de « 25 », l'alerte SondeEnEchec (deux de suite) se
// fermait (« résolu »), puis sonnait de nouveau à l'essai suivant.
//
// Coût : le fichier n'est écrit que lorsqu'une sonde tombe en panne ou
// revient (0, 1 puis 2 échecs), jamais à chaque essai, et une fois toutes
// les 5 s au plus (coupure générale : 1 000 sondes tombent ensemble).
// nil : rien de gardé.
type Suites struct {
	mu      sync.Mutex
	fichier string
	v       map[string]suite
	prevu   bool // écriture déjà prévue
}

type suite struct {
	N  int   `json:"n"`
	Le int64 `json:"le"` // dernier changement écrit (secondes)
}

// suiteMax : suite gardée plus vieille que cela : oubliée à la lecture
// (programme arrêté longtemps, sonde retirée).
const suiteMax = 30 * 24 * time.Hour

// delaiSuites : changements regroupés avant d'écrire.
const delaiSuites = 5 * time.Second

// tailleMaxSuites : fichier relu (1 000 sondes ≈ 300 Kio).
const tailleMaxSuites = 4 << 20

// OuvrirSuites : compteurs gardés dans fichier (vide : en mémoire
// seulement). Fichier absent ou illisible : on repart de zéro.
func OuvrirSuites(fichier string, t time.Time) *Suites {
	s := &Suites{fichier: fichier, v: map[string]suite{}}
	if fichier == "" {
		return s
	}
	if i, err := os.Stat(fichier); err != nil || i.Size() > tailleMaxSuites {
		return s
	}
	b, err := os.ReadFile(fichier) // #nosec G304 -- chemin fixé par le programme (son dossier d'état)
	if err != nil {
		return s
	}
	var lu map[string]suite
	if json.Unmarshal(b, &lu) != nil {
		return s
	}
	for cle, x := range lu {
		if x.N > 0 && t.Sub(time.Unix(x.Le, 0)) < suiteMax {
			s.v[cle] = x
		}
	}
	return s
}

func cleSuite(s Sonde) string { return s.Type + "|" + s.Nom + "|" + s.Cible }

// lire : essais ratés de suite connus.
func (s *Suites) lire(o Sonde) int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.v[cleSuite(o)].N
}

// noter : nouveau compte ; écrit si l'état change (en panne ou revenue).
func (s *Suites) noter(o Sonde, n int, t time.Time) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cle := cleSuite(o)
	avant := s.v[cle].N
	if n == 0 {
		delete(s.v, cle)
	} else {
		s.v[cle] = suite{N: n, Le: t.Unix()}
	}
	if s.fichier == "" || min(avant, 2) == min(n, 2) {
		return
	}
	if !s.prevu {
		s.prevu = true
		time.AfterFunc(delaiSuites, s.ecrire)
	}
}

// ecrire : au mieux, un disque plein n'arrête pas les sondes.
func (s *Suites) ecrire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prevu = false
	if b, err := json.Marshal(s.v); err == nil {
		_ = atomique.Ecrire(s.fichier, b, 0o600)
	}
}
