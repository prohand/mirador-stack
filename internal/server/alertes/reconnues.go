// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

// Fermer à la main l'alerte d'un événement passé (« C'est moi », « Clore » un
// incident, SPEC § 606). Une règle ne lit que sa mesure : c'est le serveur qui
// arrête d'écrire la série. Sa dernière valeur reste pourtant lisible cinq
// minutes ; sans ce qui suit, l'alerte se rouvrirait tout de suite.

import (
	"context"
	"slices"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// Rattrapage : une série qui n'est plus écrite reste lisible ce temps-là.
const Rattrapage = 5 * time.Minute

// dureeReconnue : avec un tour d'écriture du serveur (1 min) en plus.
const dureeReconnue = Rattrapage + time.Minute

// Fermer termine tout de suite ces alertes actives (la fin est notifiée, comme
// d'habitude). À appeler une fois leur événement reconnu en base : sinon elles
// reviennent six minutes plus tard. Renvoie combien ont été fermées.
func (m *Moteur) Fermer(ctx context.Context, ids ...int64) int {
	t := m.opt.Maintenant()
	var evs []Evenement
	m.mu.Lock()
	for _, r := range m.regles {
		for h, a := range r.alertes {
			if a.Etat != Active || a.ID == 0 || !slices.Contains(ids, a.ID) {
				continue
			}
			if m.reconnues == nil {
				m.reconnues = map[string]time.Time{}
			}
			m.reconnues[cleReconnue(r.def.Nom, a.serie)] = t.Add(dureeReconnue)
			evs = append(evs, m.resoudre(a, t))
			delete(r.alertes, h)
		}
	}
	m.mu.Unlock()
	if len(evs) == 0 {
		return 0
	}
	m.ecrire(ctx)
	m.envoyer(evs)
	return len(evs)
}

func cleReconnue(regle string, serie labels.Labels) string { return regle + "\x00" + serie.String() }

// dejaReconnue (sous verrou) : alerte fermée à la main il y a moins de six
// minutes. Les marques dépassées sont oubliées au passage.
func (m *Moteur) dejaReconnue(regle string, serie labels.Labels, ts time.Time) bool {
	if len(m.reconnues) == 0 { // presque toujours : rien à calculer
		return false
	}
	for k, fin := range m.reconnues {
		if !ts.Before(fin) {
			delete(m.reconnues, k)
		}
	}
	_, ok := m.reconnues[cleReconnue(regle, serie)]
	return ok
}
