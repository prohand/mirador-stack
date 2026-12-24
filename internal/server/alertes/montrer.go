// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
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
	// Tests web d'un agent : « nom » est tiré de l'adresse (modeles.nomCheck).
	if etq.Get("nom") != "" {
		_, nom, _ := strings.Cut(propre, "://")
		b.Set("nom", nom)
	}
	return b.Labels()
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
