// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Âge des données (SPEC § 282) : une valeur ancienne ne doit pas passer pour
// une valeur actuelle. Les pages qui lisent les dernières minutes perdent
// sans le dire les éléments d'une machine muette : elles la nomment.

// machineMuette : machine à agent qui n'envoie plus rien.
type machineMuette struct {
	Nom  string
	VuLe int64 // s Unix, dernière donnée reçue
}

// maxMuettesLues : machines muettes relues dans l'historique par page (un
// site coupé peut en faire tomber des centaines).
const maxMuettesLues = 100

// muettes : machines à agent approuvées, visibles du compte, muettes depuis
// plus de 5 min ; la plus récente d'abord. Aucune requête de métriques.
func (c *Console) muettes(ctx context.Context, t time.Time) []machineMuette {
	ms, _ := c.machines(ctx)
	var out []machineMuette
	for _, m := range ms {
		if m.Type == "agent" && m.Statut == "approuvee" && m.Version != "" && m.VuLe > 0 && t.Sub(time.Unix(m.VuLe, 0)) > delaiMuette {
			out = append(out, machineMuette{m.Nom, m.VuLe})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].VuLe != out[j].VuLe {
			return out[i].VuLe > out[j].VuLe
		}
		return comparerNaturel(out[i].Nom, out[j].Nom) < 0
	})
	return out
}

// dernieresDe : dernières valeurs connues (7 jours) de séries, pour ces
// machines seulement. Rien à lire sans machine muette, le cas normal.
func (c *Console) dernieresDe(ctx context.Context, ms []machineMuette, metriques string, t time.Time) []alertes.Echantillon {
	if len(ms) == 0 {
		return nil
	}
	noms := make([]string, 0, min(len(ms), maxMuettesLues))
	for _, m := range ms[:min(len(ms), maxMuettesLues)] {
		noms = append(noms, regexp.QuoteMeta(m.Nom))
	}
	ech, err := c.instant(ctx, `last_over_time({__name__=~"`+metriques+`", instance=~`+strconv.Quote(strings.Join(noms, "|"))+`}[7d])`, t)
	if err != nil {
		return nil
	}
	return ech
}

// muettesAvec : celles qui envoyaient cette métrique (ex. Docker).
func (c *Console) muettesAvec(ctx context.Context, metrique string, t time.Time) []machineMuette {
	ms := c.muettes(ctx, t)
	avec := map[string]bool{}
	for _, e := range c.dernieresDe(ctx, ms, metrique, t) {
		avec[e.Etiquettes.Get("instance")] = true
	}
	var out []machineMuette
	for _, m := range ms {
		if avec[m.Nom] {
			out = append(out, m)
		}
	}
	return out
}

// pagesDatees : entrées du menu dont les pages montrent des états ou des
// mesures. Absents : réglages, règles, comptes (rien n'y vieillit).
var pagesDatees = map[string]bool{"accueil": true, "machines": true, "conteneurs": true, "taches": true, "services": true,
	"sauvegardes": true, "elements": true, "sondes": true, "alertes": true, "logs": true, "bande-passante": true,
	"trafic-web": true, "ipam": true, "schema": true, "sante": true}
