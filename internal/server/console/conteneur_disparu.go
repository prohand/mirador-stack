// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"math"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"mirador-stack/internal/i18n"
)

// Conteneur qui n'envoie plus rien (SPEC § 560) : supprimé, renommé, ou sa
// machine est muette. Un ancien lien (alerte, bases de données…) menait à
// « Page introuvable », sans dire qu'il avait existé.
type donneesConteneurDisparu struct {
	Machine, Nom   string
	Vu             time.Time
	Depuis         string
	MachineMuette  bool // la machine non plus n'envoie rien
	LienLogs       string
	LienConteneurs string
}

// conteneurDisparu : faux si Mirador ne l'a pas vu en 30 jours (adresse
// fausse, ou machine hors du périmètre du compte).
func (c *Console) conteneurDisparu(q *req, machine, nom string) bool {
	ctx := q.r.Context()
	ms, err := c.machines(ctx)
	if err != nil || c.lecteur == nil {
		return false
	}
	d := donneesConteneurDisparu{Machine: machine, Nom: nom}
	connue := false
	for _, m := range ms {
		if m.Nom == machine && m.Statut == "approuvee" {
			connue, d.MachineMuette = true, q.t.Sub(time.Unix(m.VuLe, 0)) > delaiMuette
		}
	}
	if !connue || !perimetreDe(ctx).voit(machine) {
		return false
	}
	ech, err := c.instant(ctx, `min(lag(node_docker_container_running{instance=`+strconv.Quote(machine)+`,name=`+strconv.Quote(nom)+`}[30d]))`, q.t)
	if err != nil || len(ech) == 0 || math.IsNaN(ech[0].Valeur) || ech[0].Valeur < 0 {
		return false
	}
	depuis := time.Duration(ech[0].Valeur) * time.Second
	d.Vu, d.Depuis = q.t.Add(-depuis), i18n.Valeur(q.l, dureeLisible(depuis))
	d.LienLogs = "/logs?" + url.Values{"host": {machine}, "container": {nom}, "periode": {"30d"}}.Encode()
	d.LienConteneurs = "/containers?machine=" + url.QueryEscape(machine)
	c.rendreCode(q, http.StatusOK, "conteneur-disparu", nom, "conteneurs", d)
	return true
}
