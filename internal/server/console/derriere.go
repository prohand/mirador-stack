// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"sync"
	"time"

	"mirador-stack/internal/gardien"
	"mirador-stack/internal/server/alertes"
)

// Calculs refaits derrière (SPEC § 618) : un résultat long à calculer et qui
// bouge lentement est montré tout de suite, même un peu ancien ; le nouveau
// est calculé sans faire attendre la page, pour la fois suivante.

// delaiDerriere : temps laissé à un de ces calculs.
const delaiDerriere = 2 * time.Minute

type derriere struct {
	mu      sync.Mutex
	enCours map[string]bool
}

// refaireDerriere lance f à part, une seule fois à la fois par clé. Le
// périmètre du compte reste dans le contexte, mais pas ses places de lecture :
// ses autres pages n'attendent pas ce calcul.
func (c *Console) refaireDerriere(ctx context.Context, cle string, f func(context.Context)) {
	d := &c.derriere
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.enCours[cle] {
		return
	}
	if d.enCours == nil {
		d.enCours = map[string]bool{}
	}
	d.enCours[cle] = true
	ctx = alertes.PourCompte(context.WithoutCancel(ctx), 0)
	go func() {
		defer gardien.Rattraper("calcul refait derrière")
		defer func() {
			d.mu.Lock()
			delete(d.enCours, cle)
			d.mu.Unlock()
		}()
		ctx, fin := context.WithTimeout(ctx, delaiDerriere)
		defer fin()
		f(ctx)
	}()
}
