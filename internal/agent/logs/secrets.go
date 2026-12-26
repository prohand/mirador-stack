// SPDX-License-Identifier: GPL-3.0-or-later

package logs

import (
	"strings"
	"time"

	"mirador-stack/internal/agent/journal"
	"mirador-stack/internal/agent/metrics"
)

// Secrets écrits dans les logs (SPEC § 429). Le masquage protège ce qui part
// vers mirador, mais le fichier de la machine garde le secret en clair.
// L'agent compte donc, par programme et par genre, les lignes où il en a
// masqué un. Ni la ligne ni le secret ne sont gardés.

const (
	maxSecrets    = 50 // couples programme et genre ; au-delà : « autre »
	oubliSecrets  = 48 * time.Hour
	maxNomSecrets = 100
)

type cleSecret struct{ source, nom, genre string }

type compteSecret struct {
	n    uint64
	le   time.Time
	zero bool // le zéro de départ est parti : le serveur voit la première ligne
}

type comptesSecrets map[cleSecret]*compteSecret

// programme : service de l'entrée, sinon le nom qu'elle se donne. Une session
// (« session-42.scope ») change de nom à chaque connexion.
func programme(e *journal.Entree) string {
	if e.Unite == "" || strings.HasSuffix(e.Unite, ".scope") {
		return e.Ident
	}
	return e.Unite
}

// noterSecret : appelé sous t.mu.
func (t *Traitement) noterSecret(source, nom, genre string) {
	k := cleSecret{source, metrics.Propre(nom, maxNomSecrets), genre}
	c := t.secrets[k]
	if c == nil {
		if len(t.secrets) >= maxSecrets {
			k.nom = "autre"
			c = t.secrets[k]
		}
		if c == nil {
			c = &compteSecret{}
			t.secrets[k] = c
		}
	}
	c.n++
	c.le = t.horloge()
}

func (s comptesSecrets) envoyer(b *metrics.Batch, t time.Time) {
	for k, c := range s {
		if t.Sub(c.le) > oubliSecrets {
			delete(s, k)
			continue
		}
		n := c.n
		if !c.zero {
			c.zero, n = true, 0
		}
		b.Add("mirador_logs_secrets_total", float64(n), metrics.L("source", k.source), metrics.L("name", k.nom), metrics.L("kind", k.genre))
	}
}
