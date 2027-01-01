// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"path/filepath"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/majserveur"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/flotte"
)

// Suivi de la nouvelle clé de signature (SPEC § 581) : qui l'a, qui ne l'a pas
// encore et pourquoi. Tout vient des battements, aucune lecture de plus.

// silenceCle : sans contact depuis plus longtemps, une machine ne prendra pas
// la clé d'elle-même.
const silenceCle = 24 * time.Hour

// suiviCle : état du passage à la nouvelle clé.
type suiviCle struct {
	Total, Passees int
	NonConcernees  int // agents Windows et FreeBSD : pas signés
	Groupes        []groupeCle
	// Serveur : le service de mise à jour du serveur n'a pas la clé.
	Serveur bool
}

// groupeCle : machines sans la clé, pour une même raison.
type groupeCle struct {
	Classe, Titre, Aide string
	Machines            []string
}

// Complet : plus rien à faire avant l'arrêt de l'ancienne clé.
func (s suiviCle) Complet() bool { return s.Total > 0 && s.Passees == s.Total && !s.Serveur }

// construireSuiviCle classe les machines ; celles qui demandent un geste
// d'abord.
func construireSuiviCle(ms []flotte.InfoMachine, empreinte string, t time.Time) *suiviCle {
	s := &suiviCle{}
	gs := []groupeCle{
		{Classe: "erreur", Titre: "Mise à jour en échec", Aide: "La raison est dans la liste des machines, en haut de cette page."},
		{Classe: "attention", Titre: "Autre nouvelle clé", Aide: "Relancez le script d'installation sur la machine avec --cle-publique."},
		{Classe: "attention", Titre: "Sans contact depuis plus de 24 h", Aide: "La clé arrivera avec une mise à jour, une fois la machine de retour."},
		{Classe: "attention", Titre: "Mises à jour automatiques coupées", Aide: "Relancez le script d'installation sur la machine."},
		{Classe: "info", Titre: "Agent trop ancien", Aide: "Il se met d'abord à jour, puis prend la clé à la version suivante. Sans mise à jour automatique : relancez le script d'installation."},
		{Classe: "info", Titre: "En attente", Aide: "Rien à faire : la clé arrive avec la prochaine version, même si l'agent est déjà à jour."},
	}
	for _, m := range ms {
		// Demandes en attente et équipements relevés par un collecteur : pas
		// d'agent (même règle que la liste des machines).
		if m.Statut != "approuvee" || m.Version == "" {
			continue
		}
		if m.Systeme() != "linux" {
			s.NonConcernees++
			continue
		}
		s.Total++
		g := 0
		switch {
		case slices.Contains(strings.Split(m.CleDouble, ","), empreinte):
			s.Passees++
			continue
		case m.MajEchec != "":
		case m.CleDouble != "" && m.CleDouble != protocole.CleDoubleAucune && m.CleDouble != protocole.CleDoubleManuelle:
			g = 1
		case m.BattementLe < t.Add(-silenceCle).Unix():
			g = 2
		case m.CleDouble == protocole.CleDoubleManuelle:
			g = 3
		case m.CleDouble == "":
			g = 4
		default:
			g = 5
		}
		gs[g].Machines = append(gs[g].Machines, m.Nom)
	}
	s.Groupes = slices.DeleteFunc(gs, func(g groupeCle) bool { return len(g.Machines) == 0 })
	return s
}

// serveurSansCle : le service qui met à jour le serveur est installé, mais n'a
// pas encore cette clé.
func (c *Console) serveurSansCle(empreinte string) bool {
	var i majserveur.InfoService
	return c.opt.MajEtat != "" && majserveur.LireJSON(filepath.Join(c.opt.MajEtat, majserveur.NomService), &i) == nil &&
		!slices.Contains(i.Cles, empreinte)
}
