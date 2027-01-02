// SPDX-License-Identifier: GPL-3.0-or-later

package modeles

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/distant"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/secrets"
)

// VerifierDocument : configuration que l'agent accepterait (clés, types et
// bornes ; code de l'agent).
func VerifierDocument(doc []byte) error {
	d, err := distant.Decoder(bytes.NewReader(doc))
	if err != nil {
		return err
	}
	base := config.Defaut()
	base.Nom, base.Site, base.Env = "verification", "site", "env"
	base.URLMetriques = "https://exemple.invalid/api/agent/v1/metrics"
	a, err := distant.Appliquer(base, d)
	if err != nil {
		return err
	}
	// L'agent relève un rythme lent plus rapide que l'autre (fichier local
	// inconnu ici) : à la saisie, c'est une erreur, à dire.
	if d.IntervalleLent != nil && time.Duration(*d.IntervalleLent) < a.Intervalle {
		return fmt.Errorf("intervalle des données lentes %s : au moins %s (l'intervalle de collecte)", time.Duration(*d.IntervalleLent), a.Intervalle)
	}
	// Revue du 19/12, SPEC § 245 : au-delà de 1 min, les courbes et les
	// alertes se trompent (l'agent l'accepte encore pour les anciens
	// réglages, mais envoie toutes les minutes).
	if a.Intervalle > config.IntervalleMaxUtile {
		return fmt.Errorf("intervalle de collecte %s : 1 min au plus (au-delà, courbes et alertes faussées)", a.Intervalle)
	}
	return nil
}

// remplacables : règles qu'un modèle personnel peut remplacer : celles que
// remplacent les modèles livrés (seuils), jamais une autre règle fournie
// (machine muette, connexion SSH nouvelle…).
func remplacables() map[string]bool {
	out := map[string]bool{}
	for _, m := range fournis {
		for _, r := range m.Regles {
			if r.Remplace != "" {
				out[r.Remplace] = true
			}
		}
	}
	return out
}

// verifierPerso : contrôles d'un modèle personnel en plus de Valider, à
// l'enregistrement et à l'import (SPEC § 320).
func (m *Modele) verifierPerso(fournies map[string]bool) error {
	if len(m.Config) > 0 && string(m.Config) != "null" {
		if err := VerifierDocument(m.Config); err != nil {
			return fmt.Errorf("configuration : %w", err)
		}
		if secrets.Contient(m.Config) {
			return errors.New("configuration : un modèle ne porte pas de secret chiffré (le saisir dans l'interface, sur la machine)")
		}
	}
	permises := remplacables()
	for _, r := range m.Regles {
		if r.Remplace != "" && fournies[r.Remplace] && !permises[r.Remplace] {
			return fmt.Errorf("règle %s : elle ne peut pas remplacer %s (règle de base de Mirador)", r.Nom, r.Remplace)
		}
	}
	return nil
}

// assainir : modèle personnel déjà en base ou importé. « auto » (posé sans
// demander) est réservé aux modèles livrés, et une règle de base n'est jamais
// remplacée.
func (m *Modele) assainir(fournies map[string]bool) {
	m.Auto = false
	permises := remplacables()
	for i := range m.Regles {
		if r := &m.Regles[i]; fournies[r.Remplace] && !permises[r.Remplace] {
			r.Remplace = ""
		}
	}
}

// Remplace : règles que ce modèle remplace (montrées à l'import).
func (m *Modele) Remplace() []string {
	noms := map[string]bool{}
	for _, r := range m.Regles {
		if r.Remplace != "" {
			noms[r.Remplace] = true
		}
	}
	return slices.Sorted(maps.Keys(noms))
}

// reglesFournies : noms des règles posées par mirador.
func reglesFournies() map[string]bool {
	out := map[string]bool{}
	for _, r := range alertes.ReglesMirador() {
		out[r.Nom] = true
	}
	return out
}
