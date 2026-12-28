// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/flotte"
)

// Carnet d'interventions d'une machine (SPEC § 498), onglet Activité : ce
// qui a été fait à la main. Montré aussi sur les courbes de la machine, la
// page Événements et la page d'une alerte.

const (
	carnetMontre = 5
	carnetMax    = 200 // lignes lues ; les plus anciennes restent en base
)

type vueCarnet struct {
	Recentes, Anciennes []flotte.Intervention
	Total               int
	Max                 int
	Maintenant          string // date proposée
}

func (c *Console) carnetMachine(ctx context.Context, nom string, t time.Time) *vueCarnet {
	v := &vueCarnet{Max: flotte.InterventionMax, Maintenant: t.In(fuseau.Load()).Format(formatChamp)}
	is, err := flotte.Interventions(ctx, c.db, nom, perimetreDe(ctx).depuisVisible(nom, time.Unix(0, 0)), t.Add(time.Hour), carnetMax)
	c.lectureIncomplete(err, "carnetMachine")
	for i := range is {
		is[i].Qui = strings.TrimPrefix(is[i].Qui, "web:")
	}
	v.Total, v.Recentes = len(is), is
	if len(is) > carnetMontre {
		v.Recentes, v.Anciennes = is[:carnetMontre], is[carnetMontre:]
	}
	return v
}

func (c *Console) postCarnet(q *req, nom, action string) (string, error) {
	ctx, f := q.r.Context(), q.r.PostFormValue
	if action == "carnet_retirer" {
		id, _ := strconv.ParseInt(f("ligne"), 10, 64)
		return "ligne retirée du carnet", flotte.RetirerIntervention(ctx, c.db, nom, id, q.qui(), q.t)
	}
	le, err := lireDebut(f("carnet_le"), q.t)
	if err != nil {
		return "", err
	}
	return "intervention notée", flotte.NoterIntervention(ctx, c.db, nom, f("carnet_texte"), le, q.qui(), q.t)
}
