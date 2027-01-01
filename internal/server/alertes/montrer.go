// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"regexp"
	"strings"

	"github.com/prometheus/prometheus/model/labels"

	essais "mirador-stack/internal/sondes"
)

// Étiquettes montrées (SPEC § 304). Une alerte se reconnaît à ses étiquettes
// entières : le moteur, l'acquittement et le regroupement les gardent telles
// quelles. Ce qui est montré ou envoyé passe par ici : l'adresse visée
// (« cible ») y est sans identifiants, requête ni ancre.

// EtiquettesMontrees : les étiquettes d'une alerte, sans secret dans
// l'adresse visée. Rien à cacher : les mêmes étiquettes, sans copie.
func EtiquettesMontrees(etq labels.Labels) labels.Labels {
	cible := etq.Get("cible")
	propre := essais.CibleSansSecret(cible)
	if propre == cible {
		return etq
	}
	b := labels.NewBuilder(etq)
	b.Set("cible", propre)
	// Tests web d'un agent : « nom » est souvent tiré de l'adresse
	// (modeles.nomCheck). Un nom choisi par l'utilisateur est gardé.
	if nomDeCible(etq.Get("nom"), cible) {
		_, nom, _ := strings.Cut(propre, "://")
		b.Set("nom", nom)
	}
	return b.Labels()
}

// reSeparateurs : ce que modeles.nomCheck remplace ou garde selon la version.
var reSeparateurs = regexp.MustCompile(`[^a-zA-Z0-9]+`)

// nomDeCible : le nom commence comme l'adresse, il en est donc tiré. Douze
// signes suffisent : la fin est coupée ou numérotée quand deux noms sont pareils.
func nomDeCible(nom, cible string) bool {
	_, reste, _ := strings.Cut(cible, "://")
	a, b := reSeparateurs.ReplaceAllString(nom, "_"), reSeparateurs.ReplaceAllString(reste, "_")
	n := min(len(a), len(b), 12)
	return n > 0 && a[:n] == b[:n]
}

// SansSecret retire l'adresse entière des textes de l'alerte (résumé,
// description) écrits par une version d'avant la SPEC § 304.
func (a *Alerte) SansSecret() {
	cible := a.Etiquettes.Get("cible")
	if propre := essais.CibleSansSecret(cible); propre != cible {
		a.Resume = strings.ReplaceAll(a.Resume, cible, propre)
		a.Description = strings.ReplaceAll(a.Description, cible, propre)
	}
}
