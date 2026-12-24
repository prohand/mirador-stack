// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// Page d'une alerte sur un conteneur (SPEC § 333) : le conteneur en cause, sa
// mémoire et sa limite.

// regleProcesseur, regleMemoire : sujet d'une règle, d'après son expression et
// son nom.
func regleProcesseur(expr string) bool {
	e := strings.ToLower(expr)
	return strings.Contains(e, "cpu") || strings.Contains(e, "load") || strings.Contains(e, "charge")
}

func regleMemoire(expr string) bool {
	e := strings.ToLower(expr)
	return !regleProcesseur(e) && (strings.Contains(e, "mem") || strings.Contains(e, "mém") || strings.Contains(e, "oom") || strings.Contains(e, "swap"))
}

// conteneurAlerte : conteneur dont parle une alerte, et ses séries de mémoire.
type conteneurAlerte struct {
	nom               string
	docker            bool
	utilise, limite   string // noms des séries
	etiquette, valeur string // ce qui le désigne sur sa machine
}

// conteneurDeLAlerte : conteneur Docker ou LXC (Proxmox) ; nil pour une autre
// alerte (« name » sert aussi aux services et aux sondes).
func conteneurDeLAlerte(etq labels.Labels, expr string) *conteneurAlerte {
	e := strings.ToLower(expr)
	if nom := etq.Get("name"); nom != "" && (strings.Contains(e, "node_docker_container_") || strings.Contains(e, "dockerconteneur")) {
		return &conteneurAlerte{nom: nom, docker: true, utilise: "node_docker_container_memory_bytes",
			limite: "node_docker_container_memory_limit_bytes", etiquette: "name", valeur: nom}
	}
	if id := etq.Get("id"); id != "" && etq.Get("type") != "qemu" && strings.Contains(e, "mirador_pve_invite_memoire") {
		nom := id
		if n := etq.Get("nom"); n != "" {
			nom = n + " (" + id + ")"
		}
		return &conteneurAlerte{nom: nom, utilise: "mirador_pve_invite_memoire_octets",
			limite: "mirador_pve_invite_memoire_max_octets", etiquette: "id", valeur: id}
	}
	return nil
}

type memoireConteneur struct {
	Nom, Lien string
	Lignes    []ligneMemoire
}

type ligneMemoire struct {
	Quand                 string
	Utilise, Limite, Part string // Limite vide : pas de limite connue
}

// memoireDuConteneur : pic dans l'heure d'avant, début de l'alerte, et
// maintenant si elle est en cours ; nil sans mesure.
func (c *Console) memoireDuConteneur(ctx context.Context, machine string, ct conteneurAlerte, debut time.Time, enCours bool, t time.Time) *memoireConteneur {
	if machine == "" || debut.IsZero() {
		return nil
	}
	sel := `{instance="` + echapperPromQL(machine) + `",` + ct.etiquette + `="` + echapperPromQL(ct.valeur) + `"}`
	lire := func(expr string, le time.Time) float64 {
		ech, err := c.instant(ctx, "max("+expr+")", le)
		if err != nil || len(ech) == 0 || math.IsNaN(ech[0].Valeur) {
			return 0
		}
		return ech[0].Valeur
	}
	m := &memoireConteneur{Nom: ct.nom}
	if ct.docker {
		m.Lien = "/containers/" + url.PathEscape(machine) + "/" + url.PathEscape(ct.nom)
	}
	ajouter := func(quand, expr string, le time.Time) {
		v := lire(expr, le)
		if v <= 0 {
			return
		}
		l := ligneMemoire{Quand: quand, Utilise: tailleLisible(int64(v))}
		if lim := lire(ct.limite+sel, le); lim > 0 {
			l.Limite, l.Part = tailleLisible(int64(lim)), strconv.FormatFloat(v/lim*100, 'f', 0, 64)+"\u00a0%" // insécable
		}
		m.Lignes = append(m.Lignes, l)
	}
	ajouter("Pic dans l'heure d'avant", "max_over_time("+ct.utilise+sel+"[1h])", debut)
	auDebut := debut.Add(90 * time.Second) // comme causeProbable
	if auDebut.After(t) {
		auDebut = t
	}
	ajouter("Au début de l'alerte", ct.utilise+sel, auDebut)
	if enCours {
		ajouter("Maintenant", ct.utilise+sel, t)
	}
	if len(m.Lignes) == 0 {
		return nil
	}
	return m
}
