// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"hash/maphash"

	"github.com/prometheus/prometheus/model/labels"
)

// graine : secret tiré au démarrage.
var graine = maphash.MakeSeed()

// empreinte : clé d'une alerte dans la mémoire du moteur (SPEC § 319).
// labels.Hash() n'a pas de secret : deux alertes différentes pouvaient être
// fabriquées avec la même clé. Jamais écrite ni envoyée (change à chaque
// démarrage).
func empreinte(l labels.Labels) uint64 { return maphash.Comparable(graine, l) }
