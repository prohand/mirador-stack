// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
)

// Alerte instable (SPEC § 224.12) : une alerte qui s'ouvre et se ferme en
// boucle (valeur qui oscille autour du seuil, lien qui flanche) envoyait
// un message à chaque début et à chaque fin. Après InstableNombre débuts
// en InstableFenetre, le message suivant le dit une fois (« instable :
// ouverte 3 fois en 1 h ») ; ensuite ses fins sont retenues et ses
// réouvertures continuent la même alerte, sans message. Sa fin n'est
// annoncée qu'après InstableCalme sans nouveau début.
//
// Coût : une petite liste d'heures par alerte qui a commencé dans l'heure
// (quelques octets), rien sur disque. En mémoire seulement : après un
// redémarrage, le compte repart de zéro (au pire quelques messages de plus).
const (
	InstableNombre  = 3
	InstableFenetre = time.Hour
	InstableCalme   = 30 * time.Minute
)

// noterDebut (sous verrou) : retient l'heure d'un début et renvoie le
// nombre de débuts de cette alerte dans la fenêtre.
func (g *Aiguilleur) noterDebut(h labels.Labels, t time.Time) int {
	if g.debuts == nil {
		g.debuts = map[labels.Labels][]time.Time{}
	}
	l := append(garderRecents(g.debuts[h], t), t)
	g.debuts[h] = l
	return len(l)
}

// garderRecents : heures de la fenêtre seulement (liste triée).
func garderRecents(l []time.Time, t time.Time) []time.Time {
	i := 0
	for i < len(l) && t.Sub(l[i]) >= InstableFenetre {
		i++
	}
	return l[i:]
}

// enCalme (sous verrou) : aucune réouverture depuis InstableCalme.
func (g *Aiguilleur) enCalme(h labels.Labels, t time.Time) bool {
	l := g.debuts[h]
	return len(l) == 0 || t.Sub(l[len(l)-1]) >= InstableCalme
}

// purgerDebuts (sous verrou) : oublie les alertes sans début récent
// (appelé à chaque tour : la table reste petite).
func (g *Aiguilleur) purgerDebuts(t time.Time) {
	for h, l := range g.debuts {
		if l = garderRecents(l, t); len(l) == 0 {
			delete(g.debuts, h)
		} else {
			g.debuts[h] = l
		}
	}
}

// dansMessage : l'alerte d'étiquettes h est dans le message (active ou finie).
func dansMessage(m *Message, h labels.Labels) bool {
	for _, l := range [][]alertes.Alerte{m.Actives, m.Resolues} {
		for i := range l {
			if labels.Equal(l[i].Etiquettes, h) {
				return true
			}
		}
	}
	return false
}
