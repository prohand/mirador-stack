// SPDX-License-Identifier: GPL-3.0-or-later

package entrants

import (
	"time"

	"mirador-stack/internal/server/stockage"
)

// MetriqueAlerte : une série par alerte reçue, 1 tant qu'elle est ouverte,
// 0 pendant 10 min après sa fin (le moteur la ferme aussitôt, sans attendre
// que la série disparaisse). Lue par les règles WebhookEntrant* (une par
// gravité, la gravité de l'alerte venant du message).
const MetriqueAlerte = "mirador_webhook_alerte"

// Series : séries des alertes à l'instant t (instance = machine du parc si
// elle est connue ; sinon l'alerte n'est rattachée à aucune machine).
func Series(l []Alerte, t time.Time) []stockage.Serie {
	ms := t.UnixMilli()
	out := make([]stockage.Serie, 0, len(l))
	for _, a := range l {
		v := 1.0
		if !a.Fermee.IsZero() {
			v = 0
		}
		s := stockage.Serie{Points: []stockage.Point{{T: ms, V: v}}}
		for _, e := range [][2]string{{"__name__", MetriqueAlerte}, {"job", "mirador"}, {"webhook", a.Webhook},
			{"cle", a.Cle}, {"titre", a.Titre}, {"gravite", a.Gravite}, {"source", a.Source}} {
			if e[1] != "" {
				s.Remplacer(e[0], e[1])
			}
		}
		if a.Machine != "" {
			s.Remplacer("instance", a.Machine)
		}
		out = append(out, s)
	}
	return out
}

// Remplacees : alertes dont une étiquette a changé (gravité du message, nom
// du webhook, machine choisie) : l'ancienne série doit passer à 0, sinon
// elle reste à 1 pendant 5 min et l'alerte est ouverte deux fois. Renvoie
// l'ancienne forme de ces alertes, fermée à t.
func Remplacees(avant, apres []Alerte, t time.Time) []Alerte {
	type cle struct {
		id  int64
		cle string
	}
	type forme struct{ webhook, titre, gravite, source, machine string }
	formeDe := func(a Alerte) forme { return forme{a.Webhook, a.Titre, a.Gravite, a.Source, a.Machine} }
	formes := make(map[cle]forme, len(apres))
	for _, a := range apres {
		formes[cle{a.WebhookID, a.Cle}] = formeDe(a)
	}
	var out []Alerte
	for _, a := range avant {
		if f, ok := formes[cle{a.WebhookID, a.Cle}]; ok && a.Fermee.IsZero() && f != formeDe(a) {
			a.Fermee = t
			out = append(out, a)
		}
	}
	return out
}
