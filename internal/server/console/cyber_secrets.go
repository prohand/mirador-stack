// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"math"
	"net/url"
	"strconv"
	"time"
)

// Mots de passe et clés écrits dans les logs (SPEC § 429) : l'agent les
// masque avant l'envoi et compte les lignes par programme. Le secret n'arrive
// jamais ici ; il reste en clair sur la machine, d'où ce point.

var genresSecrets = map[string]string{ // #nosec G101 -- noms de genres, pas des secrets
	"mots_de_passe": "mot de passe", "tokens": "jeton ou secret", "cles_api": "clé d'API",
	"autorisation": "en-tête d'autorisation ou cookie"}

func (c *Console) secretsLogsCyber(ctx context.Context, t time.Time) groupeCyber {
	g := groupeCyber{Gravite: "attention", Titre: "Mots de passe ou clés écrits dans les logs",
		Aide: "Mirador les masque avant l'envoi : il ne les a jamais vus. Mais ils restent en clair dans les logs de la machine et dans leurs sauvegardes. Baisser le niveau de détail du programme, ou lui donner le secret par un fichier plutôt que sur la ligne de commande, puis changer ce secret. Le point part deux jours après la dernière ligne."}
	for _, e := range c.lireCyber(ctx, "secrets dans les logs", `sum by (instance, source, name, kind) (increase(mirador_logs_secrets_total[2d])) > 0`, t) {
		m, nom, source := e.Etiquettes.Get("instance"), e.Etiquettes.Get("name"), e.Etiquettes.Get("source")
		genre := genresSecrets[e.Etiquettes.Get("kind")]
		if m == "" || nom == "" || genre == "" {
			continue
		}
		v := url.Values{"host": {m}, "periode": {"7j"}}
		if source == "docker" {
			v.Set("container", nom)
		} else if u := e.Etiquettes.Get("name"); len(u) > 8 && u[len(u)-8:] == ".service" {
			v.Set("unit", u)
		} else {
			v.Set("q", strconv.Quote(nom))
		}
		n := strconv.FormatFloat(max(1, math.Round(e.Valeur)), 'f', 0, 64)
		g.Lignes = append(g.Lignes, ligneCyber{Machine: m, Objet: nom, Raisons: []raisonCyber{{genre, "× " + n}},
			Cle: coupeCle("secret-log|" + m + "|" + source + "|" + nom + "|" + e.Etiquettes.Get("kind")), Lien: "/logs?" + v.Encode(), Voir: "Voir les logs"})
	}
	return g
}
