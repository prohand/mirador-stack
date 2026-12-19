// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"strconv"
	"time"
)

// Raison précise d'une alerte (SPEC § 224.9).
//
// Une sonde en échec disait « Sonde X en échec (-) » et renvoyait à la page
// Sondes pour savoir pourquoi. La raison (délai dépassé, code 503, contenu
// absent…) est déjà envoyée par le collecteur ou le serveur dans la série
// mirador_sonde_erreur{instance, sonde, erreur} : on la lit au moment du
// message et de l'affichage de la page de l'alerte.
//
// Coût : une requête instantanée sur une ou deux séries (index par
// étiquettes), seulement pour une alerte SondeEnEchec.

// RaisonAlerte : raison précise, ou vide (règle sans raison connue, pas
// de série, lecture en erreur).
func (l *Lecteur) RaisonAlerte(ctx context.Context, a *Alerte, t time.Time) string {
	if l == nil || a == nil || a.Regle != "SondeEnEchec" {
		return ""
	}
	sonde, inst := a.Etiquettes.Get("sonde"), a.Etiquettes.Get("instance")
	if sonde == "" {
		return ""
	}
	// La plus récente (plus petit lag) si l'erreur a changé. Lue sur 65 min
	// (SPEC § 244) : une sonde peut être réglée jusqu'à 1 h entre deux
	// essais ; avant, la raison manquait 5 min après l'essai raté.
	expr := `min by (erreur) (lag(mirador_sonde_erreur{instance=` + strconv.Quote(inst) + `, sonde=` + strconv.Quote(sonde) + `}[65m]))`
	es, err := l.Instant(ctx, expr, t)
	if err != nil {
		return ""
	}
	raison, age := "", -1.0
	for _, e := range es {
		if v := e.Etiquettes.Get("erreur"); v != "" && (age < 0 || e.Valeur < age) {
			raison, age = v, e.Valeur
		}
	}
	return raison
}
