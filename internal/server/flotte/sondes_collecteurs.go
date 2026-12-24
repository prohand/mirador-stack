// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"context"
	"database/sql"
	"sync"
	"time"

	essais "mirador-stack/internal/sondes"
)

// SondesCollecteurs : noms des sondes confiées à chaque collecteur, relus au
// plus une fois par minute (SPEC § 318). La réception des métriques s'en
// sert : un collecteur n'a droit aux places des sondes que pour les siennes.
type SondesCollecteurs struct {
	DB *sql.DB

	mu  sync.Mutex
	le  time.Time
	par map[int64]map[string]bool
}

// De : sondes du collecteur ; nil si la base n'a jamais pu être lue.
func (s *SondesCollecteurs) De(machine int64) map[string]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.le) > time.Minute {
		s.le = time.Now()
		if par, err := s.lire(); err == nil {
			s.par = par
		}
	}
	if s.par == nil {
		return nil
	}
	if n := s.par[machine]; n != nil {
		return n
	}
	return map[string]bool{}
}

func (s *SondesCollecteurs) lire() (map[int64]map[string]bool, error) {
	ctx, fin := context.WithTimeout(context.Background(), 5*time.Second)
	defer fin()
	sondes, err := LireSondes(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, nom FROM machines WHERE type = 'collecteur'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]map[string]bool{}
	for rows.Next() {
		var id int64
		var nom string
		if err := rows.Scan(&id, &nom); err != nil {
			return nil, err
		}
		out[id] = map[string]bool{}
		for _, x := range sondes {
			if x.Depuis == nom && nom != essais.ServeurLocal {
				out[id][x.Nom] = true
			}
		}
	}
	return out, rows.Err()
}
