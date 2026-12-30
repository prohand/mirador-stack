// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"strings"
	"time"

	"mirador-stack/internal/marche"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/flotte"
)

// Erreurs de l'agent ou du collecteur sur la fiche machine (SPEC § 559) :
// pourquoi le programme s'est arrêté tout seul, et les tâches relancées.

// vueErreursAgent : bloc de la fiche machine (nil : rien en 30 jours).
type vueErreursAgent struct {
	Lignes     []ligneErreurAgent
	Collecteur bool
	NbRecents  int // depuis moins de 24 h : bloc ouvert, pastille de l'onglet
}

type ligneErreurAgent struct {
	Le                           time.Time
	Quoi, Cause, Detail, Version string
	Duree                        string // arrêt : temps sans le programme
	Arret                        bool
}

func (c *Console) erreursAgentDe(ctx context.Context, q *req, m flotte.InfoMachine) *vueErreursAgent {
	t := c.maintenant()
	liste, err := flotte.ListerIncidents(ctx, c.db, m.ID, t.Add(-30*24*time.Hour), 30)
	if err != nil || len(liste) == 0 {
		return nil
	}
	v := &vueErreursAgent{Collecteur: m.Type == "collecteur"}
	for _, i := range liste {
		if t.Sub(time.Unix(max(i.Le, i.Repris), 0)) < 24*time.Hour {
			v.NbRecents++
		}
		l := ligneErreurAgent{Le: time.Unix(i.Le, 0), Detail: i.Detail, Version: versionCourte(i.Version)}
		if i.Cause == protocole.IncidentTache {
			l.Quoi, l.Cause = tacheMontree(q, i.Tache), q.T("relancée toute seule")
		} else {
			a := marche.Arret{Le: i.Le, Repris: i.Repris, Cause: i.Cause}
			l.Arret, l.Quoi, l.Cause, l.Duree = true, q.T("Arrêt imprévu"), q.T(causeAgent(a)), q.T(DureeArret(a))
		}
		v.Lignes = append(v.Lignes, l)
	}
	return v
}

// causeAgent : CauseArret, avec la commande qu'on taperait sur la machine.
func causeAgent(a marche.Arret) string {
	if a.Cause == marche.Inconnu {
		return "arrêté net, souvent par manque de mémoire ou « kill -9 »"
	}
	return CauseArret(a)
}

// tacheMontree : « SNMP : switch-bureau ». Le début est un nom de tâche
// connu, traduit ; la suite est le nom d'un équipement ou d'une sonde.
func tacheMontree(q *req, tache string) string {
	debut, suite, ok := strings.Cut(tache, " : ")
	if !ok {
		return q.T(tache)
	}
	return q.T(debut) + q.T(" : ") + q.T(suite)
}
