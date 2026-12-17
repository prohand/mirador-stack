// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"errors"
	"log/slog"
	"sync"
	"time"

	"mirador-stack/internal/agent/journal"
	"mirador-stack/internal/agent/metrics"
)

// SauvegardesWindows : collecteur des sauvegardes Windows (SPEC § 236).
// Les journaux sont relus toutes les 5 minutes au plus (20 derniers
// événements utiles de chacun) ; entre deux, le dernier état est renvoyé.
// Un outil absent (journal introuvable) ne coûte qu'une requête refusée.
type SauvegardesWindows struct {
	journal *slog.Logger

	mu      sync.Mutex
	lueLe   time.Time
	etats   map[string]etatSauvegarde
	signale map[string]bool // erreur déjà écrite dans le journal de l'agent
}

// NewSauvegardesWindows prépare le collecteur.
func NewSauvegardesWindows(j *slog.Logger) *SauvegardesWindows {
	if j == nil {
		j = slog.Default()
	}
	return &SauvegardesWindows{journal: j, etats: map[string]etatSauvegarde{}, signale: map[string]bool{}}
}

// Nom du collecteur.
func (s *SauvegardesWindows) Nom() string { return "sauvegardes-windows" }

// Lent : rythme lent (60 s).
func (s *SauvegardesWindows) Lent() bool { return true }

// Collecter ajoute les tâches des outils vus.
func (s *SauvegardesWindows) Collecter(b *metrics.Batch) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.lueLe) >= 5*time.Minute {
		s.lueLe = time.Now()
		for _, o := range OutilsWindows {
			evts, err := journal.DerniersEvenements(o.Canal, o.requete(), 20)
			switch {
			case errors.Is(err, journal.ErrCanalAbsent):
				delete(s.etats, o.Nom) // outil pas installé (ou désinstallé)
				continue
			case err != nil:
				// Droit de lecture refusé au compte du service, par exemple :
				// écrit une fois, l'état précédent est gardé.
				if !s.signale[o.Nom] {
					s.journal.Warn("journal de sauvegarde illisible", "outil", o.Nom, "journal", o.Canal, "erreur", err)
					s.signale[o.Nom] = true
				}
				continue
			}
			s.signale[o.Nom] = false
			s.etats[o.Nom] = o.etat(evts)
		}
	}
	for _, o := range OutilsWindows {
		if e, ok := s.etats[o.Nom]; ok {
			ajouterSauvegardeWindows(b, o.Nom, e)
		}
	}
	return nil
}
