// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"

	"mirador-stack/internal/server/ipam"
)

// avecPingIPAM : clé « ipam_ping » du réglage « collecteur » (SPEC § 163),
// posée par le serveur, jamais saisie à la main. Sous-réseaux cochés dans
// Réglages › IPAM, envoyés aux collecteurs du même site (à tous si le
// sous-réseau n'a pas de site). Scan coupé, ou rien pour ce site : clé
// retirée.
func avecPingIPAM(ctx context.Context, db *sql.DB, brut json.RawMessage, site string, reg ipam.Reglages) (json.RawMessage, error) {
	m := map[string]json.RawMessage{}
	if len(brut) > 0 {
		if err := json.Unmarshal(brut, &m); err != nil {
			return nil, fmt.Errorf("réglage « collecteur » : %w", err)
		}
	}
	delete(m, "ipam_ping")
	if reg.Actif && reg.Ping {
		ps, err := ipam.PrefixesPing(reg.PingReseaux)
		if err != nil {
			return nil, err
		}
		var garde []string
		for _, p := range ps {
			var s string
			err := db.QueryRowContext(ctx, `SELECT site FROM ipam_reseaux WHERE prefixe = ?`, p.String()).Scan(&s)
			if err != nil && err != sql.ErrNoRows {
				return nil, err
			}
			if s == "" || s == site {
				garde = append(garde, p.String())
			}
		}
		if len(garde) > 0 {
			v, err := json.Marshal(map[string]any{"reseaux": garde, "intervalle": strconv.Itoa(reg.PingHeures) + "h"})
			if err != nil {
				return nil, err
			}
			m["ipam_ping"] = v
		}
	}
	return json.Marshal(m)
}
