// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/server/crowdsec"
)

// Mesures de CrowdSec (SPEC § 505) : ce qu'il lit, comprend et transmet. La
// question à laquelle répond cette page : « lit-il vraiment mes logs ? »

type sourceMes struct {
	crowdsec.LigneMesure
	Genre  string // syslog, traefik…
	Lues   int    // dernière heure ; un seul relevé : depuis le démarrage de CrowdSec
	Part   int    // comprises, en %
	Avis   string // muette, rien compris
	Grave  bool
	Totale int

	comprises int
}

type ligneMes struct {
	Nom        string
	A, B, C, D int
	Le         int64
}

type agentMes struct {
	Nom, Serveur, Erreur string
	Lu, Listes           int64
	Minutes              int // ce que couvre « récent »
	Sources              []sourceMes
	Scenarios, Analyses  []ligneMes
	Bouncers, Machines   []ligneMes
	WAF, Regles          []ligneMes
	Decisions            []ligneMes
}

type vueMesuresCS struct {
	Agents                          []agentMes
	Lues, Part, Bouncers, Communaut int
	Minutes                         int
}

const maxLignesVueMes = 40

func (c *Console) mesuresCrowdsec(serveur int64, plusieurs bool) *vueMesuresCS {
	v := &vueMesuresCS{}
	comprises := 0
	par := c.opt.Crowdsec.Mesures()
	for _, e := range c.opt.Crowdsec.Etats() {
		if serveur > 0 && e.ID != serveur {
			continue
		}
		for _, m := range par[e.ID] {
			a := agentMes{Nom: m.Nom, Erreur: m.Erreur, Minutes: int(m.Depuis / time.Minute)}
			if plusieurs {
				a.Serveur = e.Titre()
			}
			if !m.Le.IsZero() {
				a.Lu = m.Le.Unix()
			}
			if !m.Listes.IsZero() {
				a.Listes = m.Listes.Unix()
			}
			if a.Minutes > 0 && (v.Minutes == 0 || a.Minutes < v.Minutes) {
				v.Minutes = a.Minutes
			}
			for _, l := range m.Tableaux[crowdsec.TabSource] {
				x := sourceVueMes(l, m.Depuis)
				v.Lues += x.Lues
				comprises += x.comprises
				a.Sources = append(a.Sources, x)
			}
			slices.SortStableFunc(a.Sources, func(x, y sourceMes) int { return cmp.Compare(gravite(y), gravite(x)) })
			lignes := func(t crowdsec.Tableau, recent bool) (out []ligneMes) {
				for _, l := range m.Tableaux[t][:min(len(m.Tableaux[t]), maxLignesVueMes)] {
					n := l.Total
					if recent && a.Minutes > 0 {
						n = l.Recent
						if t == crowdsec.TabScenario {
							n[2] = l.Total[2] // « en cours » : un niveau, pas un compteur
						}
					}
					out = append(out, ligneMes{Nom: l.Nom, A: int(n[0]), B: int(n[1]), C: int(n[2]), D: int(n[3])})
				}
				return out
			}
			a.Scenarios, a.Analyses, a.WAF, a.Regles = lignes(crowdsec.TabScenario, true), lignes(crowdsec.TabAnalyse, true), lignes(crowdsec.TabWAF, true), lignes(crowdsec.TabRegle, true)
			a.Bouncers, a.Decisions, a.Machines = lignes(crowdsec.TabBouncer, true), lignes(crowdsec.TabDecision, false), lignes(crowdsec.TabMachine, false)
			for i := range a.Machines {
				a.Machines[i].Le, a.Machines[i].B = int64(a.Machines[i].B), 0
			}
			for _, l := range a.Bouncers {
				if l.A > 0 {
					v.Bouncers++
				}
			}
			for _, l := range a.Decisions {
				if o, _, _ := strings.Cut(l.Nom, " · "); o == "CAPI" || strings.HasPrefix(o, "lists") {
					v.Communaut += l.A
				}
			}
			v.Agents = append(v.Agents, a)
		}
	}
	v.Part = pctDe(int64(comprises), int64(v.Lues))
	return v
}

func gravite(x sourceMes) int {
	switch {
	case x.Grave:
		return 2
	case x.Avis != "":
		return 1
	}
	return 0
}

// sourceVueMes : une source muette ou jamais comprise ne protège de rien.
func sourceVueMes(l crowdsec.LigneMesure, depuis time.Duration) sourceMes {
	x := sourceMes{LigneMesure: l, Totale: int(l.Total[0])}
	genre, nom, ok := strings.Cut(l.Nom, " · ")
	if x.Nom = nom; ok {
		x.Genre = genre
	} else {
		x.Nom = l.Nom
	}
	base, comprises := l.Recent[0], l.Recent[1]
	if depuis == 0 { // un seul relevé : depuis le démarrage de CrowdSec
		base, comprises = l.Total[0], l.Total[1]
	}
	x.Lues, x.comprises = int(base), int(comprises)
	x.Part = pctDe(int64(comprises), int64(base))
	switch {
	case depuis >= 30*time.Minute && l.Recent[0] == 0:
		x.Avis = "plus rien lu"
	case base >= 50 && comprises == 0:
		x.Avis, x.Grave = "rien compris", true
	}
	return x
}
