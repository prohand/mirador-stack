// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
)

// CleModuleSauvegardes : clé du module « Sauvegardes » (Réglages ›
// Interface › Modules, SPEC § 236.9). Coché d'office : rangé dans
// « caches » quand on le décoche.
const CleModuleSauvegardes = "sauvegardes"

// SauvegardesCoupees : le module Sauvegardes est-il décoché ? Faux si la
// base ne répond pas : l'agent garde alors son fonctionnement d'origine
// (il lit les journaux, comme la 0.14.0).
func SauvegardesCoupees(ctx context.Context, db *sql.DB) bool {
	var s string
	if err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = 'modules'`).Scan(&s); err != nil {
		return false
	}
	var m struct {
		Caches []string `json:"caches"`
	}
	// Pas de DisallowUnknownFields : la liste des modules a d'autres champs.
	if json.Unmarshal([]byte(s), &m) != nil {
		return false
	}
	return slices.Contains(m.Caches, CleModuleSauvegardes)
}
