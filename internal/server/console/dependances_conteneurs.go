// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/notif"
)

// verifierCiblesConteneurs : avant d'enregistrer les dépendances des
// conteneurs (SPEC § 220), chaque nom doit exister : machine connue,
// conteneur vu par son agent dans les 2 derniers jours (nom complet ou
// service Compose), sonde de la page Sondes. Une faute de frappe est
// refusée tout de suite au lieu de couper le regroupement en silence.
func (c *Console) verifierCiblesConteneurs(ctx context.Context, d notif.DepConteneurs) error {
	if len(d.Liens) == 0 {
		return nil
	}
	machines := map[string]bool{}
	rows, err := c.db.QueryContext(ctx, `SELECT nom FROM machines`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			_ = rows.Close()
			return err
		}
		machines[n] = true
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	sondes := map[string]bool{}
	liste, err := flotte.LireSondes(ctx, c.db)
	if err != nil {
		return err
	}
	for _, s := range liste {
		sondes[s.Nom] = true
	}
	// Conteneurs vus (nom complet et service Compose), seulement sur les
	// machines nommées (lecture courte, même sur un grand parc).
	var noms []string
	vues := map[string]bool{}
	for _, l := range d.Liens {
		for _, m := range []string{l.Machine, l.VersMachine} {
			if m != "" && machines[m] && !vues[m] {
				vues[m] = true
				noms = append(noms, regexp.QuoteMeta(m))
			}
		}
	}
	conteneurs := map[[2]string]bool{}
	t := c.maintenant()
	ctx, fin := context.WithTimeout(ctx, delaiVerifCibles)
	defer fin()
	sel := `{instance=~"` + echapperPromQL(strings.Join(noms, "|")) + `"}`
	for _, expr := range []string{
		`max by (instance, name) (last_over_time(node_docker_container_restart_count` + sel + `[2d]))`,
		`max by (instance, service) (last_over_time(node_docker_container_compose_info` + sel + `[2d]))`,
	} {
		if len(noms) == 0 {
			break
		}
		ech, err := c.instantParc(ctx, expr, t)
		if err != nil {
			return fmt.Errorf("liste des conteneurs illisible : %w", err)
		}
		for _, e := range ech {
			nom := e.Etiquettes.Get("name")
			if nom == "" {
				nom = e.Etiquettes.Get("service")
			}
			conteneurs[[2]string{e.Etiquettes.Get("instance"), nom}] = true
		}
	}
	var errs []error
	verifier := func(n int, machine, conteneur string) {
		switch {
		case !machines[machine]:
			errs = append(errs, fmt.Errorf("ligne %d : machine « %s » inconnue", n, machine))
		case !conteneurs[[2]string{machine, conteneur}]:
			errs = append(errs, fmt.Errorf("ligne %d : conteneur « %s » jamais vu sur %s (2 derniers jours)", n, conteneur, machine))
		}
	}
	for _, l := range d.Liens {
		verifier(l.Ligne, l.Machine, l.Conteneur)
		switch {
		case l.VersSonde != "":
			if !sondes[l.VersSonde] {
				errs = append(errs, fmt.Errorf("ligne %d : sonde « %s » inconnue (page Sondes)", l.Ligne, l.VersSonde))
			}
		default:
			m := l.VersMachine
			if m == "" {
				m = l.Machine
			}
			verifier(l.Ligne, m, l.VersConteneur)
		}
		if len(errs) >= 10 {
			break
		}
	}
	return errors.Join(errs...)
}

// delaiVerifCibles : la vérification lit 2 jours de séries des machines
// nommées (rare : à l'enregistrement seulement).
const delaiVerifCibles = 10 * time.Second
