// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/flotte"
)

// sondesFaites : sondes actives, par nom, avec qui les fait (SPEC § 319).
// nil : liste illisible.
func (c *Console) sondesFaites(ctx context.Context) map[string]alertes.SondeConnue {
	liste, err := flotte.LireSondes(ctx, c.db)
	if err != nil {
		return nil
	}
	noms := make(map[string]alertes.SondeConnue, len(liste))
	for _, s := range liste {
		if !s.Pause {
			noms[s.Nom] = alertes.SondeConnue{Instance: instanceDe(s), Type: s.Type, Cible: s.Cible}
		}
	}
	return noms
}

// sondeActuelle : série de la sonde réglée, envoyée par qui la fait. Liste
// illisible : tout passe (comme avant).
func sondeActuelle(reglees map[string]alertes.SondeConnue, etq labels.Labels) bool {
	if reglees == nil {
		return true
	}
	s, ok := reglees[etq.Get("sonde")]
	return ok && s.Memes(etq)
}
