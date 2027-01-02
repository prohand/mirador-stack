// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"sync"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/heuresure"
	"mirador-stack/internal/server/notif"
)

// chercheurConteneurs : conteneurs vus par les agents dans les 10 dernières
// minutes, avec leur service Compose et ses dépendances (« depends_on »),
// pour réunir les conteneurs en boucle d'une même panne (SPEC § 220).
// Appelé une fois par minute par l'aiguillage ; deux lectures courtes.
func (s *Serveur) chercheurConteneurs() notif.ChercheurConteneurs {
	var (
		une     sync.Once
		lecteur *alertes.Lecteur
	)
	return func(ctx context.Context) ([]notif.InfoConteneur, error) {
		une.Do(func() {
			lecteur = alertes.NouveauLecteur(s.met.Requetes(), s.journal.With("composant", "conteneurs"))
		})
		t := heuresure.Maintenant()
		tous, err := lecteur.InstantParc(ctx,
			`max by (instance, name, project) (last_over_time(node_docker_container_restart_count[10m]))`, t)
		if err != nil {
			return nil, err
		}
		compose, err := lecteur.InstantParc(ctx,
			`max by (instance, name, project, service, depends_on) (last_over_time(node_docker_container_compose_info[10m]))`, t)
		if err != nil {
			return nil, err
		}
		return infosConteneurs(tous, compose), nil
	}
}

// infosConteneurs : réunit les deux lectures. Un conteneur avec deux séries
// Compose différentes (dépendances changées dans les 10 min) : « ! »
// (illisible), pour ne rien deviner.
func infosConteneurs(tous, compose []alertes.Echantillon) []notif.InfoConteneur {
	type cle struct{ machine, nom string }
	parCle := map[cle]*notif.InfoConteneur{}
	var ordre []cle
	ajouter := func(e alertes.Echantillon) *notif.InfoConteneur {
		k := cle{e.Etiquettes.Get("instance"), e.Etiquettes.Get("name")}
		if k.machine == "" || k.nom == "" {
			return nil
		}
		x := parCle[k]
		if x == nil {
			x = &notif.InfoConteneur{Machine: k.machine, Nom: k.nom, Projet: e.Etiquettes.Get("project")}
			parCle[k] = x
			ordre = append(ordre, k)
		}
		return x
	}
	for _, e := range tous {
		ajouter(e)
	}
	vuCompose := map[cle]bool{}
	for _, e := range compose {
		x := ajouter(e)
		if x == nil {
			continue
		}
		k := cle{x.Machine, x.Nom}
		svc, deps := e.Etiquettes.Get("service"), e.Etiquettes.Get("depends_on")
		if vuCompose[k] && (x.Service != svc || x.DependsOn != deps) {
			x.DependsOn = "!"
			continue
		}
		vuCompose[k] = true
		x.Service, x.DependsOn = svc, deps
	}
	out := make([]notif.InfoConteneur, 0, len(ordre))
	for _, k := range ordre {
		out = append(out, *parCle[k])
	}
	return out
}
